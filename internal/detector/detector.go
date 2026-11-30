// Package detector streams call audio to the Voicemail Detector API over gRPC, keeping a few
// long-lived connections that all calls share.
package detector

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	vdv1 "github.com/voicemaildetector/connector/api/vd/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Failure says why no verdict could be had, in the words the dialplan sees after "ERROR-".
type Failure string

const (
	FailKey         Failure = "KEY"
	FailPayment     Failure = "PAYMENT"
	FailTooMany     Failure = "TOOMANYCALLS"
	FailBusy        Failure = "BUSY"
	FailUnavailable Failure = "UNAVAILABLE"
	FailTimeout     Failure = "TIMEOUT"
	FailInternal    Failure = "INTERNAL"
)

// Error is a failure to get a verdict.
type Error struct {
	Failure Failure
	Err     error
}

func (e *Error) Error() string { return string(e.Failure) + ": " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Classify turns any error from the API into an *Error.
func Classify(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{FailTimeout, err}
	}
	s, _ := status.FromError(err)
	switch s.Code() {
	case codes.Unauthenticated, codes.PermissionDenied:
		return &Error{FailKey, err}
	case codes.ResourceExhausted:
		msg := s.Message()
		switch {
		case strings.Contains(msg, "no calls left"):
			return &Error{FailPayment, err}
		case strings.Contains(msg, "try again shortly"):
			return &Error{FailBusy, err}
		}
		return &Error{FailTooMany, err}
	case codes.DeadlineExceeded:
		return &Error{FailTimeout, err}
	case codes.Unavailable, codes.Canceled:
		return &Error{FailUnavailable, err}
	}
	return &Error{FailInternal, err}
}

// Client holds the connections to the API. Each one is its own HTTP/2 connection, so calls
// are not held to one connection's stream limit.
type Client struct {
	key   string
	conns []*grpc.ClientConn
	next  atomic.Uint32
}

// New dials the API lazily. target is host:port for TLS, or http://host:port for plaintext.
func New(target, key, userAgent string, connections int) (*Client, error) {
	creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	if t, ok := strings.CutPrefix(target, "http://"); ok {
		target, creds = t, insecure.NewCredentials()
	}
	c := &Client{key: key}
	for range max(connections, 1) {
		conn, err := grpc.NewClient("dns:///"+target,
			grpc.WithTransportCredentials(creds),
			grpc.WithUserAgent(userAgent),
			grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 30 * time.Second, Timeout: 10 * time.Second, PermitWithoutStream: true}),
		)
		if err != nil {
			c.Close()
			return nil, err
		}
		conn.Connect()
		c.conns = append(c.conns, conn)
	}
	return c, nil
}

// States returns the state of each connection, like READY or TRANSIENT_FAILURE.
func (c *Client) States() []string {
	states := make([]string, len(c.conns))
	for i, conn := range c.conns {
		states[i] = conn.GetState().String()
	}
	return states
}

// Close closes every connection.
func (c *Client) Close() {
	for _, conn := range c.conns {
		conn.Close()
	}
}

// Stream is one call being analysed.
type Stream struct {
	s      grpc.BidiStreamingClient[vdv1.StreamRequest, vdv1.StreamResponse]
	cancel context.CancelFunc
}

// Open starts a call and waits until the API is listening.
func (c *Client) Open(ctx context.Context, cfg *vdv1.Config) (*Stream, error) {
	ctx, cancel := context.WithCancel(ctx)
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+c.key)
	conn := c.conns[int(c.next.Add(1))%len(c.conns)]
	s, err := vdv1.NewDetectorServiceClient(conn).Stream(ctx, grpc.WaitForReady(false))
	if err != nil {
		cancel()
		return nil, Classify(err)
	}
	if err := s.Send(&vdv1.StreamRequest{Request: &vdv1.StreamRequest_Config{Config: cfg}}); err != nil {
		cancel()
		return nil, Classify(recvErr(s, err))
	}
	m, err := s.Recv()
	if err != nil {
		cancel()
		return nil, Classify(err)
	}
	if m.GetReady() == nil {
		cancel()
		return nil, &Error{FailInternal, fmt.Errorf("expected ready, got %v", m)}
	}
	return &Stream{s: s, cancel: cancel}, nil
}

// Send sends audio in the encoding the stream was opened with.
func (s *Stream) Send(audio []byte) error {
	return s.s.Send(&vdv1.StreamRequest{Request: &vdv1.StreamRequest_Audio{Audio: audio}})
}

// CloseSend says no more audio will come.
func (s *Stream) CloseSend() error { return s.s.CloseSend() }

// Recv returns the next message from the API.
func (s *Stream) Recv() (*vdv1.StreamResponse, error) {
	m, err := s.s.Recv()
	if err != nil {
		return nil, Classify(err)
	}
	return m, nil
}

// Close abandons the call.
func (s *Stream) Close() { s.cancel() }

// recvErr returns the server's status when a send failed because the stream had ended.
func recvErr(s grpc.BidiStreamingClient[vdv1.StreamRequest, vdv1.StreamResponse], sendErr error) error {
	if _, err := s.Recv(); err != nil {
		return err
	}
	return sendErr
}
