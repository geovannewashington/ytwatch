package captions

import (
	"strings"
	"testing"
)

const rolling = `WEBVTT
Kind: captions
Language: en

00:00:00.320 --> 00:00:18.790 align:start position:0%
 
[Music]

00:00:18.790 --> 00:00:18.800 align:start position:0%
 
 

00:00:18.800 --> 00:00:21.790 align:start position:0%
 
We're<00:00:19.039><c> no</c><00:00:19.359><c> strangers</c><00:00:19.840><c> to</c>

00:00:21.790 --> 00:00:21.800 align:start position:0%
We're no strangers to
 

00:00:21.800 --> 00:00:25.950 align:start position:0%
We're no strangers to
love.<00:00:22.800><c> You</c><00:00:23.039><c> know</c>

00:00:25.950 --> 00:00:25.960 align:start position:0%
love. You know
 

00:00:25.960 --> 00:00:29.109 align:start position:0%
love. You know
I.<00:00:27.039><c> I</c><00:00:27.279><c> feel</c>
`

func TestUnrollGivesEachLineOneCue(t *testing.T) {
	got, ok := Unroll(rolling)
	if !ok {
		t.Fatal("rolling captions were not recognised")
	}

	want := `WEBVTT

00:00:00.320 --> 00:00:18.790
[Music]

00:00:18.800 --> 00:00:21.790
We're no strangers to

00:00:21.800 --> 00:00:25.950
love. You know

00:00:25.960 --> 00:00:29.109
I. I feel

`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestCaptionsThatDoNotRollAreLeftAlone(t *testing.T) {
	plain := "WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nHello\nthere\n\n00:00:04.000 --> 00:00:06.000\nBye\n"
	if _, ok := Unroll(plain); ok {
		t.Error("plain captions were changed")
	}
	if _, ok := Unroll("not captions"); ok {
		t.Error("text without cues was changed")
	}
}

func TestARepeatedWordInANewCueIsKept(t *testing.T) {
	text := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nno\n\n" +
		"00:00:02.000 --> 00:00:03.000\nno\nno\n"
	got, ok := Unroll(text)
	if !ok || strings.Count(got, "no") != 2 {
		t.Errorf("ok %v, got %q", ok, got)
	}
}

func TestSRTLinesAreCutWhereTheNextOneStarts(t *testing.T) {
	text := "1\n00:00:18,800 --> 00:00:25,960\nWe're no strangers to\n\n" +
		"2\n00:00:21,800 --> 00:00:29,119\nlove. You know\n\n" +
		"3\n00:00:25,960 --> 00:00:30,279\nI. I feel\n"

	got, ok := Unroll(text)
	want := "1\n00:00:18,800 --> 00:00:21,800\nWe're no strangers to\n\n" +
		"2\n00:00:21,800 --> 00:00:25,960\nlove. You know\n\n" +
		"3\n00:00:25,960 --> 00:00:30,279\nI. I feel\n\n"
	if !ok || got != want {
		t.Errorf("ok %v, got:\n%s\nwant:\n%s", ok, got, want)
	}

	plain := "1\n00:00:01,000 --> 00:00:02,000\nHi\n\n2\n00:00:03,000 --> 00:00:04,000\nBye\n"
	if _, ok := Unroll(plain); ok {
		t.Error("captions that do not overlap were changed")
	}
}
