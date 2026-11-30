package bridge

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	vdv1 "github.com/voicemaildetector/connector/api/vd/v1"
	"github.com/voicemaildetector/connector/internal/detector"
	"github.com/voicemaildetector/connector/internal/g711"
)

// Stream is one call open at the API.
type Stream interface {
	Send(audio []byte) error
	CloseSend() error
	Recv() (*vdv1.StreamResponse, error)
	Close()
}

// Opener starts a call at the API and returns once the API is listening.
type Opener func(ctx context.Context, cfg *vdv1.Config) (Stream, error)

// Server answers calls from the dialplan.
type Server struct {
	Open Opener
	// OnError is the status given when no verdict could be had.
	OnError string
	// DecisionTimeoutMs is used when a call does not give one.
	DecisionTimeoutMs int
	Log               *slog.Logger
	// Version and APIState fill the answer to the status op.
	Version  string
	APIState func() []string
	Started  time.Time

	// Calls counts calls by outcome since the service started.
	Calls struct{ Human, Machine, Unknown, Failed atomic.Int64 }

	active sync.WaitGroup
}

// Wait blocks until the calls in progress are answered.
func (s *Server) Wait() { s.active.Wait() }

// headerTimeout bounds how long a caller may take to send its header.
const headerTimeout = 5 * time.Second

// margin is how long past the decision timeout to wait for the API before giving up.
const margin = 2500 * time.Millisecond

// Serve accepts calls until l is closed.
func (s *Server) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.active.Add(1)
		go func() {
			defer s.active.Done()
			s.handle(c)
		}()
	}
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	start := time.Now()
	r := bufio.NewReaderSize(c, 8192)
	c.SetReadDeadline(start.Add(headerTimeout))
	var h Header
	if err := ReadLine(r, &h); err != nil {
		s.Log.Warn("bad call header", "err", err)
		return
	}
	c.SetReadDeadline(time.Time{})
	if h.Op == "status" {
		WriteLine(c, s.status())
		return
	}
	decision := h.DecisionTimeoutMs
	if decision < 1000 || decision > 30000 {
		decision = s.DecisionTimeoutMs
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(decision)*time.Millisecond+margin)
	defer cancel()
	res, err := s.Detect(ctx, r, decision)
	if err := WriteLine(c, res); err != nil && !errors.Is(err, net.ErrClosed) {
		s.Log.Debug("caller left before the result", "call", h.Call, "err", err)
	}
	attrs := []any{"call", h.Call, "channel", h.Channel, "status", res.Status, "cause", res.Cause, "ms", time.Since(start).Milliseconds()}
	if err != nil {
		s.Log.Warn("no verdict", append(attrs, "err", err)...)
		return
	}
	s.Log.Info("verdict", attrs...)
}

// Detect streams audio (8 kHz 16-bit little-endian PCM) to the API until the first verdict.
// It always returns a result for the dialplan, and the error when there was no verdict.
func (s *Server) Detect(ctx context.Context, audio io.Reader, decisionMs int) (Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	frames := make(chan []byte, 512)
	go readFrames(ctx, audio, frames)

	watch := uint32(0)
	st, err := s.Open(ctx, &vdv1.Config{
		Encoding:          vdv1.Encoding_ENCODING_MULAW,
		SampleRate:        8000,
		DecisionTimeoutMs: uint32(decisionMs),
		WatchMs:           &watch,
	})
	if err != nil {
		return s.failed(err), err
	}
	defer st.Close()
	go send(ctx, st, frames)
	for {
		m, err := st.Recv()
		if err != nil {
			if ctx.Err() != nil {
				err = &detector.Error{Failure: detector.FailTimeout, Err: err}
			}
			return s.failed(err), err
		}
		if r := m.GetResult(); r != nil && r.GetStage() == vdv1.Stage_STAGE_DECISION {
			return s.verdict(r.GetVerdict(), r.GetAtMs()), nil
		}
		if d := m.GetDone(); d != nil {
			return s.verdict(vdv1.Verdict_VERDICT_UNKNOWN, d.GetAudioMs()), nil
		}
	}
}

func (s *Server) status() Status {
	st := Status{Version: s.Version, Started: s.Started, Calls: map[string]int64{
		"human": s.Calls.Human.Load(), "machine": s.Calls.Machine.Load(),
		"unknown": s.Calls.Unknown.Load(), "failed": s.Calls.Failed.Load(),
	}}
	if s.APIState != nil {
		st.API = s.APIState()
	}
	return st
}

func (s *Server) verdict(v vdv1.Verdict, atMs int64) Result {
	at := strconv.FormatInt(atMs, 10)
	switch v {
	case vdv1.Verdict_VERDICT_HUMAN:
		s.Calls.Human.Add(1)
		return Result{Status: "HUMAN", Cause: "HUMAN-" + at, AtMs: atMs}
	case vdv1.Verdict_VERDICT_MACHINE:
		s.Calls.Machine.Add(1)
		return Result{Status: "MACHINE", Cause: "MACHINE-" + at, AtMs: atMs}
	}
	s.Calls.Unknown.Add(1)
	return Result{Status: "NOTSURE", Cause: "UNKNOWN-" + at, AtMs: atMs}
}

func (s *Server) failed(err error) Result {
	s.Calls.Failed.Add(1)
	return Result{Status: s.OnError, Cause: "ERROR-" + string(detector.Classify(err).Failure)}
}

// quietMs is how long a line may send nothing before silence stands in for it, and keeps
// standing in until real audio comes. The API starts its own clock with the first audio and
// decides on time from then on, so gaps later in the call need nothing.
const quietMs = 1000

// batchBytes is how much audio, 60 ms of µ-law, goes in one message to the API. Fewer, larger
// messages cost much less than one per 20 ms frame.
const batchBytes = 480

// send forwards frames to the API in batches and closes the sending side when the caller has
// no more audio.
func send(ctx context.Context, st Stream, frames <-chan []byte) {
	var pending []byte
	heard := false
	var filled time.Time
	flush := func() bool {
		if len(pending) == 0 {
			return true
		}
		err := st.Send(pending)
		pending = nil
		return err == nil
	}
	quiet := time.NewTimer(quietMs * time.Millisecond)
	defer quiet.Stop()
	tick := time.NewTicker(60 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				flush()
				st.CloseSend()
				return
			}
			heard = true
			pending = append(pending, f...)
			if len(pending) >= batchBytes && !flush() {
				return
			}
		case now := <-tick.C:
			if !flush() {
				return
			}
			if !heard && !filled.IsZero() {
				if st.Send(bytes.Repeat([]byte{0xff}, int(now.Sub(filled).Milliseconds())*8)) != nil {
					return
				}
				filled = now
			}
		case now := <-quiet.C:
			if !heard {
				if st.Send(bytes.Repeat([]byte{0xff}, quietMs*8)) != nil {
					return
				}
				filled = now
			}
		case <-ctx.Done():
			return
		}
	}
}

// readFrames reads PCM from audio and sends it on as µ-law until audio ends or ctx is done.
func readFrames(ctx context.Context, audio io.Reader, frames chan<- []byte) {
	defer close(frames)
	buf := make([]byte, 3200)
	var odd []byte
	for {
		n, err := audio.Read(buf)
		if n > 0 {
			pcm := append(odd, buf[:n]...)
			odd = nil
			if len(pcm)%2 == 1 {
				odd = []byte{pcm[len(pcm)-1]}
			}
			select {
			case frames <- g711.Ulaw(make([]byte, 0, len(pcm)/2), pcm):
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			return
		}
	}
}
