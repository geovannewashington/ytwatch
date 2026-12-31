package youtube

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchTitle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("url") != "https://www.youtube.com/watch?v=h5LzbfKUomI" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"title":"A talk","author_name":"Chan"}`))
	}))
	defer server.Close()

	old := oembedURL
	oembedURL = server.URL
	defer func() { oembedURL = old }()

	title, channel, err := FetchTitle(context.Background(), "h5LzbfKUomI")
	if err != nil || title != "A talk" || channel != "Chan" {
		t.Errorf("FetchTitle = %q, %q, %v", title, channel, err)
	}
	if _, _, err := FetchTitle(context.Background(), "aaaaaaaaaaa"); err == nil {
		t.Error("a refusal gave no error")
	}
}
