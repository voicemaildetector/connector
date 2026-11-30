package sample

import "testing"

func TestEmbeddedSampleIsUsable(t *testing.T) {
	pcm, err := PCM(Machine)
	if err != nil {
		t.Fatal(err)
	}
	if len(pcm) < 16000*3 {
		t.Fatalf("only %d bytes of audio", len(pcm))
	}
	if _, err := PCM([]byte("RIFF\x00\x00\x00\x00WAVEdata\x04\x00\x00\x00abcd")); err == nil {
		t.Fatal("accepted data without format")
	}
}
