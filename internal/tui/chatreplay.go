package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/chat"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/player"
)

// chatLinger is how long the chat page stays served after mpv ended, so the
// open window can say so instead of showing a broken connection.
const chatLinger = 15 * time.Second

// openChatWindow is a variable so that tests do not start a browser.
var openChatWindow = player.OpenChatWindow

// openLiveChatWindow is the same for the chat of a live stream.
var openLiveChatWindow = player.OpenYouTubeChat

// chatWindowMsg tells how opening a chat window went.
type chatWindowMsg struct {
	video media.Video
	err   error
	stop  context.CancelFunc // ends what serves the page; nil for a live chat
}

// openLiveChat opens the chat of a stream that is on air, once for a playback.
func (m *Model) openLiveChat(v media.Video) tea.Cmd {
	if !m.cfg.Chat.Enabled || !v.IsCurrentlyLive() || m.chatOpened[v.ID] {
		return nil
	}

	m.chatOpened[v.ID] = true
	open, cfg := openLiveChatWindow, m.cfg

	return func() tea.Msg { return chatWindowMsg{video: v, err: open(v, cfg)} }
}

// openChatReplay shows the chat replay of a past stream that is playing in the
// chat window, like the live chat. The page follows the time of the video in
// mpv (see package chat). Nothing happens when the video has no chat replay,
// mpv has no control socket, or the chat is turned off.
func (m *Model) openChatReplay(v media.Video, socket string) tea.Cmd {
	if !m.cfg.Chat.Enabled || socket == "" || !v.HasChatReplay() || m.chatOpened[v.ID] {
		return nil
	}

	session := chat.NewSession(chat.Options{Title: sanitize(v.Title), Token: v.ChatReplayToken, Socket: socket})

	server, err := chat.Serve(session)
	if err != nil {
		m.status = "Chat replay" + noteMark + clean(err.Error())
		return nil
	}

	ctx, stop := context.WithCancel(m.ctx)
	go func() {
		session.Run(ctx)

		select {
		case <-ctx.Done():
		case <-time.After(chatLinger):
		}
		stop()
		server.Close()
	}()

	m.chatOpened[v.ID], m.chats[v.ID] = true, session
	open, cfg := openChatWindow, m.cfg

	return func() tea.Msg {
		err := open(server.URL, cfg)
		if err != nil {
			server.Close()
		}

		return chatWindowMsg{video: v, err: err, stop: stop}
	}
}

// chatWindowOpened says that the chat is open, or why it is not.
func (m *Model) chatWindowOpened(msg chatWindowMsg) {
	v := msg.video
	if msg.err != nil {
		delete(m.chatOpened, v.ID)
		label := "Live"
		if msg.stop != nil {
			msg.stop()
			delete(m.chats, v.ID)
			label = "Chat replay"
		}
		m.status = label + noteMark + clean(msg.err.Error())

		return
	}

	if _, playing := m.playing[v.ID]; playing {
		m.status = chatStatus(v)
	}
}
