package eagi

import (
	"bufio"
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/voicemaildetector/connector/internal/bridge"
)

const env = "agi_request: voicemaildetector\nagi_channel: SIP/x-1\nagi_uniqueid: 1.7\nagi_arg_1: 2000\nagi_arg_2: 2000\nagi_arg_3: 1000\nagi_arg_4: 3500\n\n"

func stdin() *strings.Reader {
	return strings.NewReader(env + strings.Repeat("200 result=1\n", 6))
}

func TestVerdictSetsVariables(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "agi.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	headers := make(chan bridge.Header, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var h bridge.Header
		bridge.ReadLine(bufio.NewReader(c), &h)
		headers <- h
		bridge.WriteLine(c, bridge.Result{Status: "MACHINE", Cause: "MACHINE-3100", AtMs: 3100})
	}()
	var out bytes.Buffer
	if err := Run(stdin(), &out, Options{Socket: sock, Audio: bytes.NewReader(make([]byte, 640))}); err != nil {
		t.Fatal(err)
	}
	if h := <-headers; h.Call != "1.7" || h.DecisionTimeoutMs != 3500 || h.V != bridge.Version {
		t.Fatalf("header = %+v", h)
	}
	for _, want := range []string{`SET VARIABLE VDSTATUS "MACHINE"`, `SET VARIABLE AMDSTATUS "MACHINE"`, `SET VARIABLE AMDCAUSE "MACHINE-3100"`, `SET VARIABLE VDMS "3100"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %s in\n%s", want, out.String())
		}
	}
}

func TestNoServiceIsNotSure(t *testing.T) {
	var out bytes.Buffer
	err := Run(stdin(), &out, Options{Socket: filepath.Join(t.TempDir(), "missing.sock"), Audio: bytes.NewReader(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `VDSTATUS "NOTSURE"`) || !strings.Contains(out.String(), `VDCAUSE "ERROR-NOSERVICE"`) {
		t.Fatalf("sent\n%s", out.String())
	}
}

func TestHangupSetsHangupLikeAMD(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "agi.sock")
	l, _ := net.Listen("unix", sock)
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		bufio.NewReader(c).ReadString('\x00')
	}()
	hup := make(chan os.Signal, 1)
	hup <- syscall.SIGHUP
	var out bytes.Buffer
	if err := Run(stdin(), &out, Options{Socket: sock, Audio: bytes.NewReader(nil), Hangup: hup}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `AMDSTATUS "HANGUP"`) || !strings.Contains(out.String(), `AMDCAUSE ""`) {
		t.Fatalf("sent\n%s", out.String())
	}
}

func TestDecisionTimeoutFromAMDParameters(t *testing.T) {
	cases := map[string]int{"": 5000, "2000,2000,1000,5000,120,50,4,256": 5000, "1,2,3,7000": 7000, "1,2,3,2500": 3000, "1,2,3,99999": 5000, "1,2,3,x": 5000}
	for args, want := range cases {
		var list []string
		if args != "" {
			list = strings.Split(args, ",")
		}
		if got := DecisionTimeoutMs(list); got != want {
			t.Errorf("%q: %d, want %d", args, got, want)
		}
	}
}
