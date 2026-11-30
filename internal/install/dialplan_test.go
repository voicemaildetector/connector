package install

import "testing"

const vicidial = `; VICIDIAL AMD:
;exten => 8369,n,AMD(1000)
exten => 8369,1,AGI(agi://127.0.0.1:4577/call_log)
exten => 8369,n,Playback(sip-silence)
exten => 8369,n,AMD(2000,2000,1000,5000,120,50,4,256)
exten => 8369,n,AGI(VD_amd.agi,${EXTEN})
exten => 8373,n,AMD(2000,2000,1000,5000,120,50,4,256)
[custom]
exten => s,1,Answer()
 same => n,AMD()
 same => n,GotoIf($["${AMDSTATUS}" = "MACHINE"]?vm)
`

const replaced = `; VICIDIAL AMD:
;exten => 8369,n,AMD(1000)
exten => 8369,1,AGI(agi://127.0.0.1:4577/call_log)
exten => 8369,n,Playback(sip-silence)
exten => 8369,n,EAGI(voicemaildetector,2000,2000,1000,5000,120,50,4,256)
exten => 8369,n,AGI(VD_amd.agi,${EXTEN})
exten => 8373,n,EAGI(voicemaildetector,2000,2000,1000,5000,120,50,4,256)
[custom]
exten => s,1,Answer()
 same => n,EAGI(voicemaildetector)
 same => n,GotoIf($["${AMDSTATUS}" = "MACHINE"]?vm)
`

func TestReplaceAndRestore(t *testing.T) {
	got, n := ReplaceAMD(vicidial)
	if got != replaced || n != 3 {
		t.Fatalf("replaced %d lines:\n%s", n, got)
	}
	back, n := RestoreAMD(got)
	if back != vicidial || n != 3 {
		t.Fatalf("restored %d lines:\n%s", n, back)
	}
	if _, n := ReplaceAMD(got); n != 0 {
		t.Fatalf("replaced %d lines twice", n)
	}
}

func TestLabelledPriority(t *testing.T) {
	got, n := ReplaceAMD("exten => 8369,n(amd),AMD(2000,2000)\n")
	if n != 1 || got != "exten => 8369,n(amd),EAGI(voicemaildetector,2000,2000)\n" {
		t.Fatalf("%d: %q", n, got)
	}
}
