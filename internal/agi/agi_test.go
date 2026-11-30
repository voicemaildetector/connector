package agi

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

const env = "agi_request: voicemaildetector\nagi_channel: SIP/carrier-00000001\nagi_uniqueid: 1700000000.42\nagi_arg_1: 2000\nagi_arg_2: 2000\nagi_arg_3: 1000\nagi_arg_4: 5000\n\n"

func TestStartReadsEnvironmentAndArgs(t *testing.T) {
	s, err := Start(strings.NewReader(env), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Env["uniqueid"] != "1700000000.42" || s.Env["channel"] != "SIP/carrier-00000001" {
		t.Fatalf("env = %v", s.Env)
	}
	if got := strings.Join(s.Args(), ","); got != "2000,2000,1000,5000" {
		t.Fatalf("args = %s", got)
	}
}

func TestSetVariableQuotesAndSkipsHangupLines(t *testing.T) {
	var out bytes.Buffer
	s, err := Start(strings.NewReader(env+"HANGUP\n200 result=1\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetVariable("VDCAUSE", `MACHINE "4000"`); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "SET VARIABLE VDCAUSE \"MACHINE \\\"4000\\\"\"\n" {
		t.Fatalf("sent %q", got)
	}
}

func TestDeadChannelAnswerIsErrHangup(t *testing.T) {
	s, _ := Start(strings.NewReader(env+"511 Command Not Permitted on a dead channel\n"), &bytes.Buffer{})
	if err := s.SetVariable("X", "1"); !errors.Is(err, ErrHangup) {
		t.Fatalf("err = %v", err)
	}
}

func TestUsageTextIsSkipped(t *testing.T) {
	s, _ := Start(strings.NewReader(env+"520-Invalid command syntax.  Proper usage follows:\nUsage: ...\n520 End of proper usage.\n"), &bytes.Buffer{})
	if _, err := s.Command("BOGUS"); err == nil {
		t.Fatal("want error for 520")
	}
}

func TestGetVariable(t *testing.T) {
	s, _ := Start(strings.NewReader(env+"200 result=1 (MACHINE)\n200 result=0\n"), &bytes.Buffer{})
	if v, ok, err := s.GetVariable("AMDSTATUS"); err != nil || !ok || v != "MACHINE" {
		t.Fatalf("got %q %v %v", v, ok, err)
	}
	if _, ok, err := s.GetVariable("UNSET"); err != nil || ok {
		t.Fatalf("got %v %v", ok, err)
	}
}
