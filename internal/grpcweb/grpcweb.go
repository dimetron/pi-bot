// Package grpcweb is a minimal gRPC-Web client over net/http.
//
// kagent's controller is reached through the kagent UI's nginx on the tailnet
// (https://<host>.ts.net/api/...), which forwards gRPC-Web but not native
// HTTP/2 gRPC. gRPC-Web is plain HTTP POST with length-prefixed frames, so a
// small client here avoids pulling a browser-oriented transport into Go.
package grpcweb

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

const (
	contentType  = "application/grpc-web+proto"
	trailerFlag  = 0x80
	maxFrameSize = 64 << 20
)

// Status is a non-OK gRPC status returned by the server.
type Status struct {
	Code    int
	Message string
}

func (s *Status) Error() string { return fmt.Sprintf("grpc status %d: %s", s.Code, s.Message) }

// Client calls gRPC-Web methods below BaseURL, e.g. "https://kagent.example.ts.net/api".
type Client struct {
	BaseURL string
	HTTP    *http.Client
	// Token, when set, is sent as a bearer token.
	Token string
}

// headerKey carries extra request headers in a context (WithHeader).
type headerKey struct{}

// WithHeader returns a context whose calls also send the header key: value,
// e.g. A2A-Extensions to request an optional A2A extension.
func WithHeader(ctx context.Context, key, value string) context.Context {
	h := http.Header{}
	if prev, ok := ctx.Value(headerKey{}).(http.Header); ok {
		h = prev.Clone()
	}
	h.Add(key, value)
	return context.WithValue(ctx, headerKey{}, h)
}

// Unary calls method ("pkg.Service/Method") and decodes the single reply into out.
func (c *Client) Unary(ctx context.Context, method string, in, out proto.Message) error {
	resp, err := c.post(ctx, method, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	got := false
	for frame, err := range frames(resp) {
		if err != nil {
			return err
		}
		if got {
			return fmt.Errorf("grpcweb: %s returned more than one message", method)
		}
		if err := proto.Unmarshal(frame, out); err != nil {
			return fmt.Errorf("grpcweb: decode %s: %w", method, err)
		}
		got = true
	}
	if !got {
		return fmt.Errorf("grpcweb: %s returned no message", method)
	}
	return nil
}

// Stream calls a server-streaming method and yields one decoded message per frame.
// Stopping the iteration closes the response body.
func Stream[T proto.Message](ctx context.Context, c *Client, method string, in proto.Message, newOut func() T) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		resp, err := c.post(ctx, method, in)
		if err != nil {
			yield(zero, err)
			return
		}
		defer resp.Body.Close()
		for frame, err := range frames(resp) {
			if err != nil {
				yield(zero, err)
				return
			}
			out := newOut()
			if err := proto.Unmarshal(frame, out); err != nil {
				yield(zero, fmt.Errorf("grpcweb: decode %s: %w", method, err))
				return
			}
			if !yield(out, nil) {
				return
			}
		}
	}
}

func (c *Client) post(ctx context.Context, method string, in proto.Message) (*http.Response, error) {
	body, err := proto.Marshal(in)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 5+len(body))
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(body)))
	copy(frame[5:], body)

	endpoint, err := url.JoinPath(c.BaseURL, method)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(frame))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", contentType)
	req.Header.Set("X-Grpc-Web", "1")
	if h, ok := ctx.Value(headerKey{}).(http.Header); ok {
		for k, vs := range h {
			for _, v := range vs {
				req.Header.Add(k, v)
			}
		}
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("grpcweb: %s: HTTP %d: %s", method, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	// A trailers-only reply carries the status in the HTTP headers.
	if err := statusError(resp.Header.Get("Grpc-Status"), resp.Header.Get("Grpc-Message")); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// frames yields message frames and turns the trailer frame into an error if non-OK.
func frames(resp *http.Response) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		r := bufio.NewReader(resp.Body)
		header := make([]byte, 5)
		for {
			if _, err := io.ReadFull(r, header); err != nil {
				if errors.Is(err, io.EOF) {
					return
				}
				yield(nil, fmt.Errorf("grpcweb: read frame: %w", err))
				return
			}
			size := binary.BigEndian.Uint32(header[1:5])
			if size > maxFrameSize {
				yield(nil, fmt.Errorf("grpcweb: frame of %d bytes exceeds limit", size))
				return
			}
			payload := make([]byte, size)
			if _, err := io.ReadFull(r, payload); err != nil {
				yield(nil, fmt.Errorf("grpcweb: read frame: %w", err))
				return
			}
			if header[0]&trailerFlag != 0 {
				if err := trailerError(payload); err != nil {
					yield(nil, err)
				}
				return
			}
			if !yield(payload, nil) {
				return
			}
		}
	}
}

func trailerError(payload []byte) error {
	tp := textproto.NewReader(bufio.NewReader(io.MultiReader(bytes.NewReader(payload), strings.NewReader("\r\n"))))
	h, err := tp.ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("grpcweb: parse trailers: %w", err)
	}
	return statusError(h.Get("Grpc-Status"), h.Get("Grpc-Message"))
}

func statusError(code, message string) error {
	if code == "" || code == "0" {
		return nil
	}
	n, err := strconv.Atoi(code)
	if err != nil {
		return fmt.Errorf("grpcweb: bad grpc-status %q", code)
	}
	if m, err := url.PathUnescape(message); err == nil {
		message = m
	}
	return &Status{Code: n, Message: message}
}
