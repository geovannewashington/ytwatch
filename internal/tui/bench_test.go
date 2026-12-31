package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
)

// benchModel is a screen with a full page of results, as it is during a search.
func benchModel(b *testing.B, count int) *Model {
	b.Helper()
	m := New("test")
	m.SetConfig(config.Default())
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	m.searchMode = false
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("video%06d", i)
		m.items = append(m.items, media.Video{
			ID: id, Title: fmt.Sprintf("A fairly long video title number %d about Go interfaces and generics 🎉", i),
			Channel: "Some Channel", Duration: 754, ViewCount: 1_200_000, Timestamp: float64(time.Now().Unix() - 86400*int64(i)),
			Description: "A description with several words, repeated.\n\nSecond paragraph with a link https://example.com and #tags.\n",
			Detailed:    true, URL: "https://www.youtube.com/watch?v=" + id,
		})
	}
	m.ranks = make([]int, count)
	for i := range m.ranks {
		m.ranks[i] = i * 10
	}

	return m
}

func BenchmarkView(b *testing.B) {
	m := benchModel(b, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.View()
	}
}

func BenchmarkViewWhileScrolling(b *testing.B) {
	m := benchModel(b, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.moveSelection(1)
		if m.selected >= len(m.items)-1 {
			m.jumpTo(0)
		}
		_ = m.View()
	}
}

func BenchmarkRenderResultRows(b *testing.B) {
	m := benchModel(b, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.renderResultRows(90, 44)
	}
}

func BenchmarkRenderPreview(b *testing.B) {
	m := benchModel(b, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.renderPreview(60, 44)
	}
}

func BenchmarkHeaderAndFooter(b *testing.B) {
	m := benchModel(b, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.renderHeader()
		_ = m.renderFooter()
	}
}

func BenchmarkHelp(b *testing.B) {
	m := benchModel(b, 10)
	m.showHelp = true
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.View()
	}
}

func BenchmarkKeyPress(b *testing.B) {
	m := benchModel(b, 100)
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Update(key)
		if m.selected >= len(m.items)-1 {
			m.jumpTo(0)
		}
	}
}

func BenchmarkSanitize(b *testing.B) {
	title := "A fairly long video title about Go interfaces and generics 🎉 with ünïcödé and soft­hyphens"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = sanitize(title)
	}
}

func BenchmarkInsertResults(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m := New("test")
		m.SetConfig(config.Default())
		m.width, m.height = 160, 50
		for j := 0; j < 100; j++ {
			m.insertResult(media.Video{ID: fmt.Sprintf("video%06d", j), Title: "t"}, j*10)
		}
	}
}

// BenchmarkViewLongDescription is a screen whose selected video has a long
// description, which is drawn again on every frame.
func BenchmarkViewLongDescription(b *testing.B) {
	m := benchModel(b, 100)
	m.items[0].Description = strings.Repeat("A line of a long description with https://example.com/page in it.\n", 70)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.View()
	}
}
