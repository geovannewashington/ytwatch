package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	titleTimeout  = 5 * time.Second
	maxTitleReply = 64 << 10
)

// oembedURL is a variable so that tests do not use the network.
var oembedURL = "https://www.youtube.com/oembed"

// FetchTitle returns the title and the channel of a video from the oEmbed
// address of YouTube. It is quick and is answered also where the watch page is
// refused, but it says nothing else.
func FetchTitle(ctx context.Context, id string) (title, channel string, err error) {
	ctx, cancel := context.WithTimeout(ctx, titleTimeout)
	defer cancel()

	query := url.Values{"format": {"json"}, "url": {"https://www.youtube.com/watch?v=" + id}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, oembedURL+"?"+query.Encode(), nil)
	if err != nil {
		return "", "", err
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("youtube returned %s", response.Status)
	}

	var reply struct {
		Title  string `json:"title"`
		Author string `json:"author_name"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxTitleReply)).Decode(&reply); err != nil {
		return "", "", err
	}
	if reply.Title == "" {
		return "", "", errors.New("no title")
	}

	return reply.Title, reply.Author, nil
}
