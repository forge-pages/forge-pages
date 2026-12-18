package tlsprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	porkbunURL     = "https://api.porkbun.com/api/json/v3"
	porkbunTimeout = 20 * time.Second
	// maxPorkbunResponse leaves room for a zone with tens of thousands of records.
	maxPorkbunResponse = 8 << 20
	// recordTTL is Porkbun's minimum.
	recordTTL = 600 * time.Second
)

// Record is a DNS record as the provider reports it, of any type.
type Record struct {
	ID      string
	Name    string // absolute, lowercase, without the trailing dot
	Type    string // uppercase
	Content string
}

// porkbun is a client for the DNS records of one zone. It repeats no requests: the callers inspect
// the zone again instead, because a request that failed may still have been applied.
type porkbun struct {
	url, zone      string
	apiKey, secret string
	client         *http.Client
	timeout        time.Duration
	log            *slog.Logger
}

func newPorkbun(baseURL, zone, apiKey, secret string, log *slog.Logger) *porkbun {
	if baseURL == "" {
		baseURL = porkbunURL
	}
	return &porkbun{
		url: strings.TrimSuffix(baseURL, "/"), zone: zone, apiKey: apiKey, secret: secret, timeout: porkbunTimeout, log: log,
		// A redirect would send the credentials to another URL.
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// porkbunError is a request the API refused.
type porkbunError struct {
	status  int
	code    string
	message string
}

func (e *porkbunError) Error() string {
	text := e.message
	if text == "" {
		text = "HTTP " + strconv.Itoa(e.status)
	}
	if e.code != "" {
		text += " (" + e.code + ")"
	}
	return text
}

func hasCode(err error, code string) bool {
	var pe *porkbunError
	return errors.As(err, &pe) && pe.code == code
}

type porkbunResponse struct {
	Status   string           `json:"status"`
	Code     string           `json:"code"`
	Message  string           `json:"message"`
	Warnings []string         `json:"warnings"`
	Records  *[]porkbunRecord `json:"records"`
}

type porkbunRecord struct {
	ID      flexString `json:"id"`
	Name    string     `json:"name"`
	Type    string     `json:"type"`
	Content string     `json:"content"`
}

// flexString accepts a JSON string or number. Porkbun uses both for record IDs.
type flexString string

func (s *flexString) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, (*string)(s))
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*s = flexString(n.String())
	return nil
}

// records lists every record of the zone except SOA and the provider's own NS records.
func (p *porkbun) records(ctx context.Context) ([]Record, error) {
	res, err := p.call(ctx, "reading the DNS zone", nil, "retrieve", p.zone)
	if err != nil {
		return nil, err
	}
	if res.Records == nil {
		// Treating this as an empty zone would hide conflicts.
		return nil, p.fail("reading the DNS zone", errors.New("the response has no records"), time.Time{})
	}
	out := make([]Record, len(*res.Records))
	for i, r := range *res.Records {
		out[i] = Record{ID: string(r.ID), Name: normalizeName(r.Name), Type: strings.ToUpper(strings.TrimSpace(r.Type)), Content: r.Content}
	}
	return out, nil
}

// create adds a record. An identical existing record counts as success.
func (p *porkbun) create(ctx context.Context, name, recordType, content string) error {
	sub, err := p.relative(name)
	if err != nil {
		return err
	}
	_, err = p.call(ctx, "creating the "+recordType+" record at "+name, map[string]any{
		"name": sub, "type": recordType, "content": content, "ttl": int(recordTTL.Seconds()),
	}, "create", p.zone)
	if hasCode(err, "DUPLICATE_RECORD") {
		return nil
	}
	return err
}

// remove deletes one record. A record that is already gone counts as success.
func (p *porkbun) remove(ctx context.Context, r Record) error {
	if r.ID == "" {
		return p.fail("deleting a DNS record", fmt.Errorf("the record at %s has no ID", r.Name), time.Time{})
	}
	_, err := p.call(ctx, "deleting the "+r.Type+" record at "+r.Name, nil, "delete", p.zone, r.ID)
	if hasCode(err, "INVALID_RECORD_ID") {
		return nil
	}
	return err
}

// removeTXT deletes every TXT record at a name.
func (p *porkbun) removeTXT(ctx context.Context, name string) error {
	sub, err := p.relative(name)
	if err != nil {
		return err
	}
	_, err = p.call(ctx, "deleting the TXT records at "+name, nil, "deleteByNameType", p.zone, "TXT", sub)
	return err
}

// relative converts an absolute name below the zone. The apex is refused: nothing here manages it.
func (p *porkbun) relative(name string) (string, error) {
	sub, ok := strings.CutSuffix(name, "."+p.zone)
	if !ok || sub == "" {
		return "", fmt.Errorf("%s is not below the DNS zone %s", name, p.zone)
	}
	return sub, nil
}

func (p *porkbun) call(ctx context.Context, action string, fields map[string]any, path ...string) (*porkbunResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	body := map[string]any{"apikey": p.apiKey, "secretapikey": p.secret}
	for k, v := range fields {
		body[k] = v
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	target := p.url + "/dns"
	for _, s := range path {
		target += "/" + url.PathEscape(s)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return nil, p.fail(action, err, time.Time{})
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "forge-pages")
	resp, err := p.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL adds only noise
		}
		return nil, p.fail(action, err, time.Time{})
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPorkbunResponse+1))
	if err != nil {
		return nil, p.fail(action, err, time.Time{})
	}
	if len(raw) > maxPorkbunResponse {
		return nil, p.fail(action, errors.New("the response is too large"), time.Time{})
	}
	var out porkbunResponse
	decodeErr := json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusOK || decodeErr == nil && out.Status != "SUCCESS" {
		refused := &porkbunError{status: resp.StatusCode, code: out.Code, message: out.Message}
		return nil, p.fail(action, refused, retryAfter(resp, time.Now()))
	}
	if decodeErr != nil {
		return nil, p.fail(action, fmt.Errorf("invalid response: %w", decodeErr), time.Time{})
	}
	for _, w := range out.Warnings { // for example that the zone isn't delegated to Porkbun
		p.log.WarnContext(ctx, "porkbun warning", "action", action, "warning", p.clean(w))
	}
	return &out, nil
}

func (p *porkbun) fail(action string, err error, retryAt time.Time) error {
	return &Error{msg: p.clean("Porkbun: " + action + ": " + err.Error()), retryAt: retryAt, err: err}
}

// clean also removes the credentials, in case the API echoes them.
func (p *porkbun) clean(s string) string {
	// Redact the longer credential first in case it contains the shorter one.
	longer, shorter := p.apiKey, p.secret
	if len(longer) < len(shorter) {
		longer, shorter = shorter, longer
	}
	s = strings.ReplaceAll(s, longer, "[redacted]")
	s = strings.ReplaceAll(s, shorter, "[redacted]")
	return clean(s)
}

// retryAfter reads the Retry-After header of a refused request.
func retryAfter(resp *http.Response, now time.Time) time.Time {
	v := resp.Header.Get("Retry-After")
	if s, err := strconv.Atoi(v); err == nil && s >= 0 && s <= 7*24*3600 {
		return now.Add(time.Duration(s) * time.Second)
	}
	if at, err := http.ParseTime(v); err == nil {
		return at
	}
	return time.Time{}
}

func normalizeName(name string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
}
