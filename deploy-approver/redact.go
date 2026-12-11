package main

import (
	"io"
	"regexp"
)

// Telegram puts the bot token in the URL path (https://api.telegram.org/bot<id>:<token>/method), and
// net/http's *url.Error prints that whole URL. Anything that logs or returns such an error would carry the token.
// So every log line goes through redactWriter, and an error sent back to a caller goes through redactString.
var botTokenRE = regexp.MustCompile(`bot[0-9]+:[A-Za-z0-9_-]+`)

const botTokenMask = "bot***"

func redactString(s string) string {
	return botTokenRE.ReplaceAllString(s, botTokenMask)
}

// redactWriter masks the bot token in whatever is written through it. log.Logger writes one whole line per call,
// so a token is never split across two writes. It reports the length of the INPUT, as log expects.
type redactWriter struct {
	w io.Writer
}

func (r redactWriter) Write(p []byte) (int, error) {
	if _, err := r.w.Write(botTokenRE.ReplaceAll(p, []byte(botTokenMask))); err != nil {
		return 0, err
	}
	return len(p), nil
}
