package observationlink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
)

// Client reads one worker host's archive. It is an observationexport.Reader,
// so callers page and resume exactly as they do on a local archive.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

func NewClient(rawURL, token string, httpClient *http.Client) (*Client, error) {
	base, err := url.Parse(rawURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil ||
		base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
		return nil, errors.New("observation link: worker URL must be a plain http(s) origin")
	}
	if err := validateToken(token); err != nil {
		return nil, err
	}
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 15 * time.Second}}
	if httpClient != nil {
		copied := *httpClient
		client = &copied
	}
	// The token is for this worker only; it must never follow a redirect elsewhere.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{base: base, token: token, http: client}, nil
}

func (c *Client) Open(ctx context.Context, topology string, snapshot *observationexport.Snapshot, position observationexport.Position) (observationexport.Stream, error) {
	s := &stream{client: c, topology: topology, next: position}
	if err := s.request(ctx, snapshot); err != nil {
		return nil, err
	}
	return s, nil
}

type stream struct {
	client   *Client
	topology string
	snapshot observationexport.Snapshot
	next     observationexport.Position
	body     io.ReadCloser
	lines    *bufio.Reader
	received int // records in the current response
}

func (s *stream) Snapshot() observationexport.Snapshot { return s.snapshot }

func (s *stream) Close() error {
	if s.body == nil {
		return nil
	}
	body := s.body
	s.body = nil
	return body.Close()
}

// request starts one response at s.next. A nil pin adopts the worker's current
// snapshot; later responses must report exactly the snapshot already adopted.
func (s *stream) request(ctx context.Context, pin *observationexport.Snapshot) error {
	query := url.Values{"sequence": {strconv.FormatUint(s.next.Sequence, 10)}, "offset": {strconv.FormatInt(s.next.Offset, 10)}}
	if pin != nil {
		query.Set("tail_sequence", strconv.FormatUint(pin.TailSequence, 10))
		query.Set("tail_bytes", strconv.FormatInt(pin.TailBytes, 10))
		query.Set("prefix_digest", pin.PrefixDigest)
		if pin.Extend {
			query.Set("extend", "1")
		}
	}
	target := *s.client.base
	target.Path = "/v1/archives/" + url.PathEscape(s.topology) + "/records"
	target.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.client.token)
	resp, err := s.client.http.Do(req)
	if err != nil {
		return errors.New("observation link: worker unreachable")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNotFound:
			return observationexport.ErrNotCaptured
		case http.StatusConflict:
			return observationexport.ErrChanged
		case http.StatusUnprocessableEntity:
			return observationexport.ErrUnsupported
		}
		return fmt.Errorf("observation link: worker answered %d", resp.StatusCode)
	}
	s.body, s.lines, s.received = resp.Body, bufio.NewReaderSize(resp.Body, 64<<10), 0
	first, err := s.read()
	if err != nil || first.Snapshot == nil {
		s.Close()
		return errors.New("observation link: response did not start with a snapshot")
	}
	if pin != nil && pin.Extend && resp.Header.Get("X-Sysfield-Archive-Extended") != "1" {
		s.Close()
		return observationexport.ErrUnsupported
	}
	if pin != nil && !pin.Extend && *first.Snapshot != *pin {
		s.Close()
		return observationexport.ErrChanged
	}
	s.snapshot = *first.Snapshot
	return nil
}

func (s *stream) read() (frame, error) {
	var f frame
	line, err := s.lines.ReadBytes('\n')
	if err != nil {
		// Includes a clean EOF: every complete response ends with an end frame.
		return f, errors.New("observation link: stream interrupted")
	}
	if json.Unmarshal(line, &f) != nil {
		return f, errors.New("observation link: malformed frame")
	}
	return f, nil
}

func (s *stream) Next(ctx context.Context) (observationexport.Record, error) {
	for {
		if s.body == nil {
			return observationexport.Record{}, errors.New("observation link: stream closed")
		}
		f, err := s.read()
		if err != nil {
			return observationexport.Record{}, err
		}
		switch {
		case f.Record != nil:
			s.received++
			s.next = f.Record.Next
			return observationexport.Record{EventID: f.Record.EventID, Sequence: f.Record.Sequence, Offset: f.Record.Offset,
				JSON: f.Record.Line, Next: f.Record.Next}, nil
		case f.End == endComplete:
			return observationexport.Record{}, io.EOF
		case f.End == endMore && s.received > 0:
			s.Close()
			pinned := s.snapshot
			if err := s.request(ctx, &pinned); err != nil {
				return observationexport.Record{}, err
			}
		default:
			return observationexport.Record{}, errors.New("observation link: unexpected frame")
		}
	}
}

var _ observationexport.Reader = (*Client)(nil)
