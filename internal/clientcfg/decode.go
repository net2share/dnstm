package clientcfg

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// ErrDamaged means that a link is incomplete or was changed on the way.
var ErrDamaged = errors.New("the link is damaged or incomplete: copy it again, from dnst:// to its end and nothing after it. On a command line, put it in single quotes")

// DecodeReverse reads a dnst:// URL in either form. The text may have more
// around it, such as quotes or the whole command that 'reverse add' prints.
// dnstm only opens reverse tunnels, so of the readable form it reads what those
// have. For any other URL, the types are set.
func DecodeReverse(text string) (*ClientConfig, error) {
	_, rest, ok := strings.Cut(text, urlPrefix)
	if !ok {
		return nil, errors.New("not a dnst:// link")
	}
	// Copying can break a long link into lines: it ends at an empty one.
	rest, _, _ = strings.Cut(strings.ReplaceAll(rest, "\r", ""), "\n\n")
	rest = strings.ReplaceAll(rest, "\n", "")
	if i := strings.IndexAny(rest, "'\"` \t"); i >= 0 {
		rest = rest[:i]
	}
	if !strings.Contains(rest, "/") {
		var cfg ClientConfig
		data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(rest, "="))
		if err != nil || json.Unmarshal(data, &cfg) != nil {
			return nil, ErrDamaged
		}
		return &cfg, nil
	}
	u, err := url.Parse(urlPrefix + rest)
	if err != nil {
		return nil, ErrDamaged
	}
	query, err := url.ParseQuery(u.RawQuery)
	path := strings.Split(strings.Trim(u.Path, "/"), "/")
	if err != nil || len(path) != 2 {
		return nil, ErrDamaged
	}
	var domains []string
	if list := query.Get("domains"); list != "" {
		domains = strings.Split(list, ",")
	}
	return &ClientConfig{
		Tag: u.Fragment,
		Transport: TransportConfig{
			Type:        path[0],
			Domain:      u.Host,
			Domains:     domains,
			PubKey:      query.Get("pubkey"),
			RecordType:  query.Get("record-type"),
			IdleTimeout: query.Get("idle-timeout"),
			KeepAlive:   query.Get("keepalive"),
		},
		Backend: BackendConfig{Type: path[1], Secret: query.Get("secret")},
	}, nil
}
