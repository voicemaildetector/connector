package bridge

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	vdv1 "github.com/voicemaildetector/connector/api/vd/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// fakeStream answers with the verdict once it has received the given amount of µ-law audio.
type fakeStream struct {
	mu      sync.Mutex
	got     int
	closed  bool
	after   int
	answer  *vdv1.StreamResponse
	replies chan *vdv1.StreamResponse
	done    chan struct{}
	ctx     context.Context
}

// open is the Opener for f: like a real stream, it ends when the call's context does.
func (f *fakeStream) open(ctx context.Context, _ *vdv1.Config) (Stream, error) {
	f.ctx = ctx
	return f, nil
}

func newFake(after int, answer *vdv1.StreamResponse) *fakeStream {
	return &fakeStream{after: after, answer: answer, replies: make(chan *vdv1.StreamResponse, 2), done: make(chan struct{})}
}

func (f *fakeStream) Send(b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := f.got
	f.got += len(b)
	if f.answer != nil && before < f.after && f.got >= f.after {
		f.replies <- f.answer
	}
	return nil
}

func (f *fakeStream) CloseSend() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		f.replies <- &vdv1.StreamResponse{Response: &vdv1.StreamResponse_Done{Done: &vdv1.Done{AudioMs: int64(f.got / 8)}}}
	}
	return nil
}

func (f *fakeStream) Recv() (*vdv1.StreamResponse, error) {
	select {
	case m := <-f.replies:
		return m, nil
	case <-f.done:
		return nil, status.Error(codes.Canceled, "closed")
	case <-f.ctx.Done():
		return nil, status.Error(codes.Canceled, f.ctx.Err().Error())
	}
}

func (f *fakeStream) Close() { close(f.done) }

func result(v vdv1.Verdict, at int64) *vdv1.StreamResponse {
	return &vdv1.StreamResponse{Response: &vdv1.StreamResponse_Result{Result: &vdv1.Result{Verdict: v, Stage: vdv1.Stage_STAGE_DECISION, AtMs: at}}}
}

func server(open Opener) *Server {
	return &Server{Open: open, OnError: "NOTSURE", DecisionTimeoutMs: 5000, Log: slog.New(slog.DiscardHandler)}
}

func TestVerdictAfterEnoughAudio(t *testing.T) {
	f := newFake(16000, result(vdv1.Verdict_VERDICT_MACHINE, 2000))
	var cfg *vdv1.Config
	s := server(func(ctx context.Context, c *vdv1.Config) (Stream, error) { cfg = c; return f.open(ctx, c) })
	r, err := s.Detect(context.Background(), &slowPCM{remaining: 5 * 16000}, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if r != (Result{Status: "MACHINE", Cause: "MACHINE-2000", AtMs: 2000}) {
		t.Fatalf("result = %+v", r)
	}
	if cfg.GetEncoding() != vdv1.Encoding_ENCODING_MULAW || cfg.GetDecisionTimeoutMs() != 5000 || cfg.GetWatchMs() != 0 {
		t.Fatalf("config = %v", cfg)
	}
}

func TestEndOfAudioWithoutVerdictIsNotSure(t *testing.T) {
	f := newFake(0, nil)
	s := server(f.open)
	r, err := s.Detect(context.Background(), bytes.NewReader(make([]byte, 3200)), 5000)
	if err != nil || r.Status != "NOTSURE" || r.Cause != "UNKNOWN-200" {
		t.Fatalf("result = %+v, err = %v", r, err)
	}
	if s.Calls.Unknown.Load() != 1 {
		t.Fatal("not counted")
	}
}

func TestOpenFailuresUseOnError(t *testing.T) {
	cases := map[string]error{
		"ERROR-PAYMENT":      status.Error(codes.ResourceExhausted, "this account has no calls left: buy a plan"),
		"ERROR-TOOMANYCALLS": status.Error(codes.ResourceExhausted, "too many calls in progress for this key"),
		"ERROR-BUSY":         status.Error(codes.ResourceExhausted, "too many calls at once, try again shortly"),
		"ERROR-KEY":          status.Error(codes.Unauthenticated, "bad key"),
		"ERROR-UNAVAILABLE":  status.Error(codes.Unavailable, "connection refused"),
	}
	for cause, openErr := range cases {
		s := server(func(context.Context, *vdv1.Config) (Stream, error) { return nil, openErr })
		s.OnError = "HUMAN"
		r, err := s.Detect(context.Background(), bytes.NewReader(nil), 5000)
		if err == nil || r.Status != "HUMAN" || r.Cause != cause {
			t.Errorf("%s: result = %+v", cause, r)
		}
	}
}

func TestSilentAPITimesOut(t *testing.T) {
	f := newFake(0, nil)
	s := server(f.open)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	r, err := s.Detect(ctx, &slowPCM{remaining: 1 << 30}, 5000)
	if err == nil || r.Cause != "ERROR-TIMEOUT" {
		t.Fatalf("result = %+v", r)
	}
}

func TestSocketRoundTrip(t *testing.T) {
	f := newFake(800, result(vdv1.Verdict_VERDICT_HUMAN, 100))
	s := server(f.open)
	a, b := net.Pipe()
	go s.handle(a)
	if err := WriteLine(b, Header{V: Version, Call: "1.1", DecisionTimeoutMs: 3000}); err != nil {
		t.Fatal(err)
	}
	go b.Write(make([]byte, 1600))
	var r Result
	if err := ReadLine(bufio.NewReader(b), &r); err != nil {
		t.Fatal(err)
	}
	if r.Status != "HUMAN" {
		t.Fatalf("result = %+v", r)
	}
}

// slowPCM is silence delivered 20 ms at a time.
type slowPCM struct{ remaining int }

func (p *slowPCM) Read(b []byte) (int, error) {
	if p.remaining <= 0 {
		return 0, io.EOF
	}
	time.Sleep(time.Millisecond)
	n := min(len(b), 320, p.remaining)
	clear(b[:n])
	p.remaining -= n
	return n, nil
}

func TestSilenceFillsGapsInTheAudio(t *testing.T) {
	f := newFake(2400, result(vdv1.Verdict_VERDICT_HUMAN, 300))
	s := server(f.open)
	pr, pw := io.Pipe()
	defer pw.Close()
	start := time.Now()
	r, err := s.Detect(context.Background(), pr, 5000)
	if err != nil || r.Status != "HUMAN" {
		t.Fatalf("result = %+v, err = %v", r, err)
	}
	if took := time.Since(start); took < 950*time.Millisecond || took > 1400*time.Millisecond {
		t.Fatalf("verdict after %v of silence, want about 1 s", took)
	}
}
