// Command fakeapi stands in for the Voicemail Detector API in tests that cannot reach it. It
// speaks the same gRPC service, but decides with a plain rule on loudness: a greeting that
// talks without pause for two seconds is a machine, a short "hello?" followed by silence is a
// person. It is for testing the plumbing, not for telling people from machines.
package main

import (
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"strings"

	vdv1 "github.com/voicemaildetector/connector/api/vd/v1"
	"github.com/voicemaildetector/connector/internal/g711"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const frameMs = 20

type service struct {
	vdv1.UnimplementedDetectorServiceServer
	key string
}

func (s *service) Stream(st grpc.BidiStreamingServer[vdv1.StreamRequest, vdv1.StreamResponse]) error {
	md, _ := metadata.FromIncomingContext(st.Context())
	if auth := md.Get("authorization"); len(auth) == 0 || strings.TrimPrefix(auth[0], "Bearer ") != s.key {
		return status.Error(codes.Unauthenticated, "unknown API key")
	}
	first, err := st.Recv()
	if err != nil {
		return err
	}
	cfg := first.GetConfig()
	if cfg == nil || cfg.GetEncoding() != vdv1.Encoding_ENCODING_MULAW {
		return status.Error(codes.InvalidArgument, "send a µ-law config first")
	}
	timeout := int64(cfg.GetDecisionTimeoutMs())
	if timeout == 0 {
		timeout = 6000
	}
	if err := st.Send(&vdv1.StreamResponse{Response: &vdv1.StreamResponse_Ready{Ready: &vdv1.Ready{}}}); err != nil {
		return err
	}
	var d decider
	var pending []byte
	for {
		m, err := st.Recv()
		end := errors.Is(err, io.EOF)
		if err != nil && !end {
			return err
		}
		pending = append(pending, m.GetAudio()...)
		for len(pending) >= 8*frameMs {
			if v := d.frame(pending[:8*frameMs], timeout); v != vdv1.Verdict_VERDICT_UNSPECIFIED {
				return finish(st, v, d.ms)
			}
			pending = pending[8*frameMs:]
		}
		if end {
			return finish(st, vdv1.Verdict_VERDICT_UNKNOWN, d.ms)
		}
	}
}

func finish(st grpc.BidiStreamingServer[vdv1.StreamRequest, vdv1.StreamResponse], v vdv1.Verdict, ms int64) error {
	if v != vdv1.Verdict_VERDICT_UNKNOWN {
		r := &vdv1.Result{Verdict: v, Stage: vdv1.Stage_STAGE_DECISION, AtMs: ms}
		if err := st.Send(&vdv1.StreamResponse{Response: &vdv1.StreamResponse_Result{Result: r}}); err != nil {
			return err
		}
	}
	return st.Send(&vdv1.StreamResponse{Response: &vdv1.StreamResponse_Done{Done: &vdv1.Done{AudioMs: ms, Reason: "verdict given"}}})
}

// decider follows the loudness of 20 ms frames.
type decider struct {
	ms, talk, quiet int64
}

func (d *decider) frame(ulaw []byte, timeout int64) vdv1.Verdict {
	d.ms += frameMs
	var sum int64
	for _, b := range ulaw {
		v := int64(g711.Decode(b))
		sum += v * v
	}
	if sum/int64(len(ulaw)) > 300*300 {
		d.talk += frameMs + d.quiet
		d.quiet = 0
	} else if d.talk > 0 {
		d.quiet += frameMs
	}
	switch {
	case d.talk >= 2000:
		return vdv1.Verdict_VERDICT_MACHINE
	case d.talk > 0 && d.quiet >= 800:
		return vdv1.Verdict_VERDICT_HUMAN
	case d.ms >= timeout:
		return vdv1.Verdict_VERDICT_UNKNOWN
	}
	return vdv1.Verdict_VERDICT_UNSPECIFIED
}

func main() {
	addr := flag.String("addr", "127.0.0.1:29191", "address to listen on")
	key := flag.String("key", "vd_test", "API key to accept")
	flag.Parse()
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	g := grpc.NewServer()
	vdv1.RegisterDetectorServiceServer(g, &service{key: *key})
	log.Printf("fake API on %s", *addr)
	log.Fatal(g.Serve(l))
}
