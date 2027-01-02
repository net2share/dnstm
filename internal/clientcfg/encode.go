package clientcfg

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const urlPrefix = "dnst://"

// Encode returns cfg in the base64-JSON form: dnst://<base64url(JSON)>.
func Encode(cfg *ClientConfig) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("config is nil")
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("failed to marshal config: %w", err)
	}
	return urlPrefix + base64.RawURLEncoding.EncodeToString(data), nil
}

// EncodeReadable returns cfg in the human-readable form:
// dnst://<domain>/<transport>/<backend>?<params>#<tag>. The certificate and
// key travel as base64url of their DER bytes (spec §2.4).
func EncodeReadable(cfg *ClientConfig) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("config is nil")
	}
	tr, be := cfg.Transport, cfg.Backend
	var params []string
	add := func(name, value string) {
		if value != "" {
			// Spaces as %20, not "+", which some parsers keep.
			params = append(params, name+"="+strings.ReplaceAll(url.QueryEscape(value), "+", "%20"))
		}
	}
	der := func(what, pemText string) (string, error) {
		if pemText == "" {
			return "", nil
		}
		block, _ := pem.Decode([]byte(pemText))
		if block == nil {
			return "", fmt.Errorf("the %s is not PEM", what)
		}
		return base64.RawURLEncoding.EncodeToString(block.Bytes), nil
	}

	if len(tr.Domains) > 0 {
		params = append(params, "domains="+strings.Join(tr.Domains, ",")) // nothing in a domain needs escaping
	}
	add("pubkey", tr.PubKey)
	cert, err := der("certificate", tr.Cert)
	if err != nil {
		return "", err
	}
	add("cert", cert)
	add("record-type", tr.RecordType)
	if tr.DnsttCompat {
		add("dnstt-compat", "true")
	}
	if tr.ClientIDSize > 0 {
		add("clientid-size", strconv.Itoa(tr.ClientIDSize))
	}
	add("idle-timeout", tr.IdleTimeout)
	add("keepalive", tr.KeepAlive)
	add("user", be.User)
	add("password", be.Password)
	pk, err := der("private key", be.PK)
	if err != nil {
		return "", err
	}
	add("pk", pk)
	add("method", be.Method)
	add("secret", be.Secret)

	u := url.URL{
		Scheme:   "dnst",
		Host:     tr.Domain,
		Path:     "/" + tr.Type + "/" + be.Type,
		RawQuery: strings.Join(params, "&"),
		Fragment: cfg.Tag,
	}
	return u.String(), nil
}
