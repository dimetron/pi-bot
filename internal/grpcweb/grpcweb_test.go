package grpcweb

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func frame(flag byte, payload []byte) []byte {
	b := make([]byte, 5+len(payload))
	b[0] = flag
	binary.BigEndian.PutUint32(b[1:5], uint32(len(payload)))
	copy(b[5:], payload)
	return b
}

func msg(t *testing.T, s string) []byte {
	t.Helper()
	b, err := proto.Marshal(wrapperspb.String(s))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func server(t *testing.T, handler func(w http.ResponseWriter, body []byte)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pkg.Svc/Method" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != contentType {
			t.Errorf("content-type = %s", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		handler(w, body)
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL + "/api", Token: "tok"}
}

func TestUnaryRoundTrip(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, body []byte) {
		var in wrapperspb.StringValue
		if err := proto.Unmarshal(body[5:], &in); err != nil || in.Value != "ping" {
			t.Errorf("request = %v %v", in.Value, err)
		}
		w.Write(frame(0, msg(t, "pong")))
		w.Write(frame(trailerFlag, []byte("grpc-status: 0\r\n")))
	})
	var out wrapperspb.StringValue
	if err := c.Unary(context.Background(), "pkg.Svc/Method", wrapperspb.String("ping"), &out); err != nil {
		t.Fatal(err)
	}
	if out.Value != "pong" {
		t.Fatalf("got %q", out.Value)
	}
}

func TestUnaryTrailerError(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ []byte) {
		w.Write(frame(trailerFlag, []byte("grpc-status: 5\r\ngrpc-message: agent%20not%20found\r\n")))
	})
	err := c.Unary(context.Background(), "pkg.Svc/Method", wrapperspb.String(""), &wrapperspb.StringValue{})
	var st *Status
	if !errors.As(err, &st) || st.Code != 5 || st.Message != "agent not found" {
		t.Fatalf("err = %v", err)
	}
}

func TestTrailersOnlyHeaderStatus(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ []byte) {
		w.Header().Set("Grpc-Status", "16")
		w.Header().Set("Grpc-Message", "unauthenticated")
	})
	err := c.Unary(context.Background(), "pkg.Svc/Method", wrapperspb.String(""), &wrapperspb.StringValue{})
	var st *Status
	if !errors.As(err, &st) || st.Code != 16 {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPError(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ []byte) { http.Error(w, "bad gateway", http.StatusBadGateway) })
	if err := c.Unary(context.Background(), "pkg.Svc/Method", wrapperspb.String(""), &wrapperspb.StringValue{}); err == nil {
		t.Fatal("want error")
	}
}

func TestStreamYieldsEachFrame(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ []byte) {
		for _, s := range []string{"a", "b", "c"} {
			w.Write(frame(0, msg(t, s)))
			w.(http.Flusher).Flush()
		}
		w.Write(frame(trailerFlag, []byte("grpc-status: 0\r\n")))
	})
	var got []string
	for m, err := range Stream(context.Background(), c, "pkg.Svc/Method", wrapperspb.String(""), func() *wrapperspb.StringValue { return &wrapperspb.StringValue{} }) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, m.Value)
	}
	if len(got) != 3 || got[2] != "c" {
		t.Fatalf("got %v", got)
	}
}

func TestStreamTrailerErrorAfterMessages(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ []byte) {
		w.Write(frame(0, msg(t, "a")))
		w.Write(frame(trailerFlag, []byte("grpc-status: 13\r\ngrpc-message: boom\r\n")))
	})
	var n int
	var last error
	for _, err := range Stream(context.Background(), c, "pkg.Svc/Method", wrapperspb.String(""), func() *wrapperspb.StringValue { return &wrapperspb.StringValue{} }) {
		if err != nil {
			last = err
			break
		}
		n++
	}
	var st *Status
	if n != 1 || !errors.As(last, &st) || st.Code != 13 {
		t.Fatalf("n=%d err=%v", n, last)
	}
}

func TestWithHeaderSendsExtraHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Write(frame(0, msg(t, "ok")))
		w.Write(frame(trailerFlag, []byte("grpc-status: 0\r\n")))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	parent := WithHeader(context.Background(), "A2A-Extensions", "https://example.dev/ext/v1")
	ctx := WithHeader(parent, "X-Other", "1")
	if err := c.Unary(ctx, "pkg.Svc/Method", wrapperspb.String("x"), &wrapperspb.StringValue{}); err != nil {
		t.Fatal(err)
	}
	if got.Get("A2A-Extensions") != "https://example.dev/ext/v1" || got.Get("X-Other") != "1" {
		t.Fatalf("headers = %v", got)
	}
	// The parent context is not changed by a derived WithHeader.
	if h := parent.Value(headerKey{}).(http.Header); h.Get("X-Other") != "" {
		t.Fatalf("parent headers changed: %v", h)
	}
}
