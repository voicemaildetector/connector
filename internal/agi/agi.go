// Package agi speaks the Asterisk Gateway Interface from the script side: the environment
// Asterisk sends first, then one command at a time, each answered by a status line.
package agi

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// ErrHangup is returned once Asterisk reports that the channel hung up and the session is over.
var ErrHangup = errors.New("agi: channel hung up")

// Session is one AGI conversation over a script's standard input and output.
type Session struct {
	// Env holds the agi_* variables without their prefix: "uniqueid", "channel", "arg_1", ….
	Env map[string]string

	mu sync.Mutex
	r  *bufio.Reader
	w  io.Writer
}

// Response is the status line Asterisk answers to a command.
type Response struct {
	Code   int
	Result int
	Data   string
}

// Start reads the environment block that opens every AGI session.
func Start(r io.Reader, w io.Writer) (*Session, error) {
	s := &Session{Env: map[string]string{}, r: bufio.NewReader(r), w: w}
	for {
		line, err := s.readLine()
		if err != nil {
			return nil, fmt.Errorf("agi: reading environment: %w", err)
		}
		if line == "" {
			return s, nil
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		s.Env[strings.TrimPrefix(key, "agi_")] = strings.TrimSpace(value)
	}
}

// Args returns the arguments the dialplan passed to the script, in order.
func (s *Session) Args() []string {
	var args []string
	for i := 1; ; i++ {
		v, ok := s.Env["arg_"+strconv.Itoa(i)]
		if !ok {
			return args
		}
		args = append(args, v)
	}
}

// Command sends one command and waits for its status line.
func (s *Session) Command(cmd string) (Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := io.WriteString(s.w, cmd+"\n"); err != nil {
		return Response{}, err
	}
	for {
		line, err := s.readLine()
		if err != nil {
			return Response{}, err
		}
		if line == "HANGUP" {
			continue
		}
		if r, ok := parseResponse(line); ok {
			if r.Code == 511 {
				return r, ErrHangup
			}
			if r.Code != 200 {
				return r, fmt.Errorf("agi: %q answered %d %s", cmd, r.Code, r.Data)
			}
			return r, nil
		}
	}
}

// SetVariable sets a channel variable.
func (s *Session) SetVariable(name, value string) error {
	_, err := s.Command(fmt.Sprintf("SET VARIABLE %s %s", name, Quote(value)))
	return err
}

// GetVariable reads a channel variable; ok is false when it is not set.
func (s *Session) GetVariable(name string) (value string, ok bool, err error) {
	r, err := s.Command("GET VARIABLE " + name)
	if err != nil || r.Result != 1 {
		return "", false, err
	}
	return strings.TrimSuffix(strings.TrimPrefix(r.Data, "("), ")"), true, nil
}

// Verbose writes a message to the Asterisk console at the given verbosity level.
func (s *Session) Verbose(msg string, level int) error {
	_, err := s.Command(fmt.Sprintf("VERBOSE %s %d", Quote(msg), level))
	return err
}

// Quote wraps a value as one AGI argument.
func Quote(v string) string {
	v = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ", "\r", " ").Replace(v)
	return `"` + v + `"`
}

func (s *Session) readLine() (string, error) {
	line, err := s.r.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// parseResponse reads "200 result=1 (value)" style lines; multi-line usage text is skipped.
func parseResponse(line string) (Response, bool) {
	if len(line) < 4 || line[3] != ' ' {
		return Response{}, false
	}
	code, err := strconv.Atoi(line[:3])
	if err != nil {
		return Response{}, false
	}
	r := Response{Code: code}
	rest := line[4:]
	if v, ok := strings.CutPrefix(rest, "result="); ok {
		num, data, _ := strings.Cut(v, " ")
		r.Result, _ = strconv.Atoi(num)
		r.Data = data
	} else {
		r.Data = rest
	}
	return r, true
}
