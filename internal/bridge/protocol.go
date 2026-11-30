// Package bridge is the service between the dialplan and the API. Each call connects to its
// Unix socket, sends one header line, then raw audio; the service answers one result line.
package bridge

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Version of the line protocol between the dialplan helper and the service.
const Version = 1

// Header opens a call. Audio follows it: 16-bit little-endian linear PCM, 8 kHz, mono.
type Header struct {
	V int `json:"v"`
	// Op is empty for a call, or "status" to ask how the service is doing.
	Op                string `json:"op,omitempty"`
	Call              string `json:"call,omitempty"`
	Channel           string `json:"channel,omitempty"`
	DecisionTimeoutMs int    `json:"decision_timeout_ms,omitempty"`
}

// Result is the service's answer: what the dialplan variables are set to.
type Result struct {
	// Status is HUMAN, MACHINE or NOTSURE.
	Status string `json:"status"`
	// Cause is the verdict and when it was given, like MACHINE-1840, or ERROR-<reason>.
	Cause string `json:"cause"`
	// AtMs is the audio heard when the verdict was given.
	AtMs int64 `json:"at_ms"`
}

// Status is the answer to the "status" op.
type Status struct {
	Version string `json:"version"`
	// API is the state of each connection to the API: READY, CONNECTING, IDLE or TRANSIENT_FAILURE.
	API     []string         `json:"api"`
	Calls   map[string]int64 `json:"calls"`
	Started time.Time        `json:"started"`
}

// WriteLine writes v as one line of JSON.
func WriteLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadLine reads one line of JSON into v.
func ReadLine(r *bufio.Reader, v any) error {
	line, err := r.ReadBytes('\n')
	if err != nil {
		return err
	}
	if err := json.Unmarshal(line, v); err != nil {
		return fmt.Errorf("bad line from peer: %w", err)
	}
	return nil
}
