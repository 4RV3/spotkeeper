package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
)

// h8 returns a short hash of s for logs: enough to tell values apart between
// attempts and days without writing the value itself. Empty stays empty.
func h8(s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

// sidHash returns h8 of the sid parameter of a turnstile URL, looked up in the
// query and then in the fragment.
func sidHash(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	sid := u.Query().Get("sid")
	if sid == "" {
		if f, err := url.ParseQuery(u.Fragment); err == nil {
			sid = f.Get("sid")
		}
	}
	return h8(sid)
}
