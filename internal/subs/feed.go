package subs

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// feedBase is where the feeds are.
	feedBase = "https://www.youtube.com/feeds/videos.xml"

	// maxFeedSize bounds what is read from the network. A feed of 15 videos is
	// about 25 KB.
	maxFeedSize = 1 << 20

	// fetchTimeout is how long a feed may take.
	fetchTimeout = 15 * time.Second
)

// Result is what a read of a feed brought.
type Result struct {
	// NotModified is set when the feed did not change since the ETag or the date
	// that were sent, so there is nothing else.
	NotModified  bool
	Name         string
	Entries      []Entry
	ETag         string
	LastModified string
}

// Fetcher reads feeds. The zero value reads them from YouTube.
type Fetcher struct {
	// Base is the address of the feeds, for tests.
	Base   string
	Client *http.Client
}

// client is the client of a zero Fetcher. A feed has no reason to send the
// user to another site, so a redirect to one is an error.
func client() *http.Client {
	return &http.Client{
		Timeout: fetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" || req.URL.Host != "www.youtube.com" {
				return errors.New("the feed moved somewhere else")
			}

			return nil
		},
	}
}

// Fetch reads the feed of a channel. When etag or lastModified are set, they go
// with the request, and a feed that did not change answers NotModified.
func (f Fetcher) Fetch(ctx context.Context, id, etag, lastModified string) (Result, error) {
	if !channelID.MatchString(id) {
		return Result{}, errors.New("not a channel ID")
	}

	base := f.Base
	if base == "" {
		base = feedBase
	}
	address := base + "?channel_id=" + url.QueryEscape(id)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0")
	request.Header.Set("Accept", "application/atom+xml, application/xml")
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		request.Header.Set("If-Modified-Since", lastModified)
	}

	c := f.Client
	if c == nil {
		c = client()
	}

	response, err := c.Do(request)
	if err != nil {
		return Result{}, err
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusNotModified:
		return Result{NotModified: true}, nil
	case http.StatusOK:
	case http.StatusNotFound:
		return Result{}, errors.New("YouTube has no feed for this channel")
	default:
		return Result{}, fmt.Errorf("YouTube answered HTTP %d", response.StatusCode)
	}

	result, err := Parse(io.LimitReader(response.Body, maxFeedSize), id)
	if err != nil {
		return Result{}, err
	}
	result.ETag = clip(response.Header.Get("ETag"), maxTagLen)
	result.LastModified = clip(response.Header.Get("Last-Modified"), maxTagLen)
	if strings.ContainsAny(result.ETag+result.LastModified, "\r\n") {
		result.ETag, result.LastModified = "", ""
	}

	return result, nil
}

// atom is the part of a feed that is read.
type atom struct {
	ChannelID string `xml:"channelId"` // without the UC
	Title     string `xml:"title"`
	Entries   []struct {
		VideoID   string `xml:"videoId"`
		Title     string `xml:"title"`
		Published string `xml:"published"`
		Link      []struct {
			Rel  string `xml:"rel,attr"`
			Href string `xml:"href,attr"`
		} `xml:"link"`
		Group struct {
			Community struct {
				Statistics struct {
					Views string `xml:"views,attr"`
				} `xml:"statistics"`
			} `xml:"community"`
		} `xml:"group"`
	} `xml:"entry"`
}

// Parse reads a feed. It is for the feed of the channel with id: a feed of
// another channel is an error. What comes from the network is checked: the
// video IDs, the dates and the length of the texts.
func Parse(r io.Reader, id string) (Result, error) {
	var feed atom
	if err := xml.NewDecoder(r).Decode(&feed); err != nil {
		return Result{}, fmt.Errorf("the feed is not readable: %w", err)
	}

	if strings.TrimPrefix(id, "UC") != strings.TrimPrefix(feed.ChannelID, "UC") {
		return Result{}, errors.New("the feed is of another channel")
	}

	result := Result{Name: clip(strings.TrimSpace(feed.Title), maxTextLen)}
	for _, e := range feed.Entries {
		published, err := time.Parse(time.RFC3339, strings.TrimSpace(e.Published))
		if err != nil || !videoID.MatchString(e.VideoID) {
			continue
		}

		entry := Entry{ID: e.VideoID, Title: clip(strings.TrimSpace(e.Title), maxTextLen), Published: published.Unix()}
		for _, l := range e.Link {
			if l.Rel == "alternate" && strings.Contains(l.Href, "/shorts/") {
				entry.Short = true // the feed links a Short to its own page
			}
		}
		if views, err := strconv.ParseInt(strings.TrimSpace(e.Group.Community.Statistics.Views), 10, 64); err == nil && views > 0 {
			entry.Views = views
		}

		result.Entries = append(result.Entries, entry)
		if len(result.Entries) >= MaxEntries {
			break
		}
	}

	slices.SortStableFunc(result.Entries, func(a, b Entry) int {
		switch {
		case a.Published > b.Published:
			return -1
		case a.Published < b.Published:
			return 1
		}

		return 0
	})

	return result, nil
}
