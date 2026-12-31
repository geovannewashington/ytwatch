package player

import (
	"context"
	"testing"
	"time"
)

func TestTwoLookupsOfOneVideoDoNotWriteAtTheSameTime(t *testing.T) {
	done, err := waitTurn(context.Background(), "a.json")
	if err != nil {
		t.Fatal(err)
	}

	other, err := waitTurn(context.Background(), "b.json")
	if err != nil {
		t.Fatal(err)
	}
	other()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := waitTurn(ctx, "a.json"); err == nil {
		t.Error("a cancelled lookup got a turn")
	}

	second := make(chan func())
	go func() {
		next, _ := waitTurn(context.Background(), "a.json")
		second <- next
	}()
	select {
	case <-second:
		t.Fatal("the second lookup did not wait")
	case <-time.After(30 * time.Millisecond):
	}

	done()
	select {
	case next := <-second:
		next()
	case <-time.After(5 * time.Second):
		t.Fatal("the second lookup never got its turn")
	}
}
