// Package eagi is what Asterisk runs for each call through EAGI(voicemaildetector,…): it hands the
// call's audio to the local service and sets the verdict as channel variables, the same ones
// AMD() sets.
package eagi

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/voicemaildetector/connector/internal/agi"
	"github.com/voicemaildetector/connector/internal/bridge"
)

// DefaultDecisionTimeoutMs is used when the dialplan gives no AMD() parameters.
const DefaultDecisionTimeoutMs = 5000

// Options are what Run needs besides the AGI streams.
type Options struct {
	Socket string
	// Audio is the channel's audio, file descriptor 3 under EAGI.
	Audio io.Reader
	// Hangup fires when Asterisk reports the hangup with SIGHUP.
	Hangup <-chan os.Signal
}

// Main runs the helper on the process's own streams and returns the exit code.
func Main(socket string) int {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	signal.Ignore(syscall.SIGPIPE)
	err := Run(os.Stdin, os.Stdout, Options{Socket: socket, Audio: os.NewFile(3, "eagi-audio"), Hangup: hup})
	if err != nil {
		fmt.Fprintln(os.Stderr, "voicemaildetector:", err)
		return 1
	}
	return 0
}

// Run handles one call.
func Run(stdin io.Reader, stdout io.Writer, o Options) error {
	s, err := agi.Start(stdin, stdout)
	if err != nil {
		return err
	}
	decision := DecisionTimeoutMs(s.Args())
	start := time.Now()
	res, hungUp := detect(s, o, decision)
	if hungUp {
		res = bridge.Result{Status: "HANGUP", Cause: "HANGUP"}
	}
	vars := [][2]string{
		{"VDSTATUS", res.Status},
		{"VDCAUSE", res.Cause},
		{"VDMS", strconv.FormatInt(res.AtMs, 10)},
		{"AMDSTATUS", res.Status},
		{"AMDCAUSE", amdCause(res)},
	}
	for _, v := range vars {
		if err := s.SetVariable(v[0], v[1]); err != nil {
			return err
		}
	}
	s.Verbose(fmt.Sprintf("voicemaildetector: %s (%s) after %d ms", res.Status, res.Cause, time.Since(start).Milliseconds()), 3)
	return nil
}

func detect(s *agi.Session, o Options, decision int) (bridge.Result, bool) {
	failed := bridge.Result{Status: "NOTSURE", Cause: "ERROR-NOSERVICE"}
	c, err := net.DialTimeout("unix", o.Socket, time.Second)
	if err != nil {
		return failed, false
	}
	defer c.Close()
	h := bridge.Header{V: bridge.Version, Call: s.Env["uniqueid"], Channel: s.Env["channel"], DecisionTimeoutMs: decision}
	if err := bridge.WriteLine(c, h); err != nil {
		return failed, false
	}
	go func() {
		// Asterisk hands over 20 ms at a time; passing 60 ms per write wakes the service a third
		// as often.
		buf := make([]byte, 960)
		for {
			n, err := io.ReadFull(o.Audio, buf)
			if n > 0 {
				if _, werr := c.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	results := make(chan bridge.Result, 1)
	go func() {
		var r bridge.Result
		if err := bridge.ReadLine(bufio.NewReader(c), &r); err != nil {
			r = failed
		}
		results <- r
	}()
	deadline := time.NewTimer(time.Duration(decision)*time.Millisecond + 4*time.Second)
	defer deadline.Stop()
	select {
	case r := <-results:
		return r, false
	case <-o.Hangup:
		return bridge.Result{}, true
	case <-deadline.C:
		return bridge.Result{Status: "NOTSURE", Cause: "ERROR-TIMEOUT"}, false
	}
}

// DecisionTimeoutMs reads the AMD() parameters given to the helper: the fourth one,
// totalAnalysisTime, is the longest the call may wait, as it was with AMD(). The API takes no
// less than 3000 ms, so a shorter one waits 3000.
func DecisionTimeoutMs(args []string) int {
	if len(args) >= 4 {
		if ms, err := strconv.Atoi(args[3]); err == nil && ms >= 1000 && ms <= 30000 {
			return max(ms, 3000)
		}
	}
	return DefaultDecisionTimeoutMs
}

// amdCause matches AMD(): empty on hangup, the cause otherwise.
func amdCause(r bridge.Result) string {
	if r.Status == "HANGUP" {
		return ""
	}
	return r.Cause
}
