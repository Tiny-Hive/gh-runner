package main

import (
	"bytes"
	"errors"
	"log"
	"net/url"
	"strings"
	"testing"
)

const fakeToken = "123456789:AAFAKEFAKEFAKEFAKEFAKEFAKEFAKEFAKE_0-x"

// the shape of the real lines: a *url.Error carries the whole URL, token included
func realisticErr() error {
	return &url.Error{
		Op:  "Post",
		URL: "https://api.telegram.org/bot" + fakeToken + "/getUpdates",
		Err: errors.New("read: connection reset by peer"),
	}
}

func TestRedactWriterHidesTokenInLoggedError(t *testing.T) {
	var buf bytes.Buffer
	l := log.New(redactWriter{w: &buf}, "", 0)
	l.Printf("getUpdates error: %v", realisticErr())
	out := buf.String()
	if strings.Contains(out, fakeToken) || strings.Contains(out, "AAFAKE") || strings.Contains(out, "123456789") {
		t.Fatalf("token still in log line: %q", out)
	}
	if !strings.Contains(out, "api.telegram.org/bot***/getUpdates") {
		t.Fatalf("want bot*** in the line, got %q", out)
	}
	if !strings.Contains(out, "read: connection reset by peer") {
		t.Fatalf("the rest of the line must stay: %q", out)
	}
}

func TestRedactWriterReportsInputLength(t *testing.T) {
	var buf bytes.Buffer
	w := redactWriter{w: &buf}
	in := []byte("send TG failed: " + realisticErr().Error() + "\n")
	n, err := w.Write(in)
	if err != nil || n != len(in) {
		t.Fatalf("Write returned (%d, %v), want (%d, nil): log expects the input length", n, err, len(in))
	}
}

func TestRedactWriterLeavesOrdinaryLinesAlone(t *testing.T) {
	var buf bytes.Buffer
	w := redactWriter{w: &buf}
	line := "deployed abc1234 to tiny-hive-dev\n"
	w.Write([]byte(line))
	if buf.String() != line {
		t.Fatalf("changed an ordinary line: %q", buf.String())
	}
}

func TestRedactStringForHTTPBody(t *testing.T) {
	got := redactString(realisticErr().Error())
	if strings.Contains(got, "AAFAKE") || !strings.Contains(got, "bot***") {
		t.Fatalf("bad redaction: %q", got)
	}
}
