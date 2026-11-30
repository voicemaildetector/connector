// Command voicemaildetector connects Asterisk to the Voicemail Detector API.
//
// Run as "voicemaildetector serve" it is the local service that holds the API key and the
// connections to the API. Run by Asterisk through EAGI(voicemaildetector,…) it hands one call's
// audio to that service and sets VDSTATUS, VDCAUSE and the AMDSTATUS and AMDCAUSE that AMD()
// would set.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	vdv1 "github.com/voicemaildetector/connector/api/vd/v1"
	"github.com/voicemaildetector/connector/internal/bridge"
	"github.com/voicemaildetector/connector/internal/config"
	"github.com/voicemaildetector/connector/internal/detector"
	"github.com/voicemaildetector/connector/internal/eagi"
	"github.com/voicemaildetector/connector/internal/install"
	"github.com/voicemaildetector/connector/internal/sample"
	"golang.org/x/term"
)

// version is set at build time.
var version = "dev"

const usage = `voicemaildetector connects Asterisk to the Voicemail Detector API.

Usage:
  voicemaildetector setup [-key vd_…]      set up the service next to Asterisk (as root)
  voicemaildetector test [file.wav]        send a recording through the service and print the verdict
  voicemaildetector doctor                 check every piece and say what is missing
  voicemaildetector enable                 replace AMD() with the connector in extensions.conf
  voicemaildetector disable                put AMD() back
  voicemaildetector status                 show the service's connections and call counts
  voicemaildetector serve                  run the service (systemd does this after setup)
  voicemaildetector version                print the version

In the dialplan, in place of AMD() and with the same parameters:
  EAGI(voicemaildetector,2000,2000,1000,5000,120,50,4,256)
It sets VDSTATUS (HUMAN, MACHINE, NOTSURE or HANGUP), VDCAUSE, VDMS, and AMDSTATUS and
AMDCAUSE as AMD() does. When no verdict could be had, VDCAUSE starts with ERROR-.
`

var commands = map[string]func(args []string) error{
	"serve":   serve,
	"setup":   setup,
	"test":    test,
	"doctor":  doctor,
	"enable":  func(args []string) error { return dialplan(args, true) },
	"disable": func(args []string) error { return dialplan(args, false) },
	"status":  status,
	"version": func([]string) error { fmt.Println(version); return nil },
}

func main() {
	if os.Getenv("AST_AGI_DIR") != "" && (len(os.Args) < 2 || commands[os.Args[1]] == nil) {
		os.Exit(eagi.Main(socketPath()))
	}
	if len(os.Args) < 2 || commands[os.Args[1]] == nil {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := commands[os.Args[1]](os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "voicemaildetector:", err)
		os.Exit(1)
	}
}

func socketPath() string {
	if s := os.Getenv("VOICEMAILDETECTOR_SOCKET"); s != "" {
		return s
	}
	return config.DefaultSocket
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	path := fs.String("config", config.DefaultPath, "settings file")
	fs.Parse(args)
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	if cfg.Key == "" {
		return fmt.Errorf("no API key: set key = vd_… in %s", *path)
	}
	client, err := detector.New(cfg.API, cfg.Key, "voicemaildetector-connector/"+version, cfg.Connections)
	if err != nil {
		return err
	}
	defer client.Close()

	l, err := listen(cfg.Socket, cfg.SocketGroup, log)
	if err != nil {
		return err
	}
	srv := &bridge.Server{
		Open: func(ctx context.Context, c *vdv1.Config) (bridge.Stream, error) {
			return client.Open(ctx, c)
		},
		OnError:           cfg.OnError,
		DecisionTimeoutMs: cfg.DecisionTimeoutMs,
		Log:               log,
		Version:           version,
		APIState:          client.States,
		Started:           time.Now(),
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		l.Close()
	}()
	log.Info("listening", "socket", l.Addr().String(), "api", cfg.API, "version", version)
	if err := srv.Serve(l); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { srv.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(35 * time.Second):
	}
	return nil
}

// listen takes the socket from systemd when it passes one, or opens it and lets the
// Asterisk group connect to it.
func listen(path, group string, log *slog.Logger) (net.Listener, error) {
	if os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) && os.Getenv("LISTEN_FDS") == "1" {
		return net.FileListener(os.NewFile(3, "systemd-socket"))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	mode := os.FileMode(0o660)
	if g, err := user.LookupGroup(group); err == nil {
		gid, _ := strconv.Atoi(g.Gid)
		if err := os.Chown(path, -1, gid); err != nil {
			log.Warn("could not give the socket to the Asterisk group; anyone on this host may use it", "group", group, "err", err)
			mode = 0o666
		}
	} else {
		log.Warn("no such group; anyone on this host may use the socket", "group", group)
		mode = 0o666
	}
	return l, os.Chmod(path, mode)
}

func setup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	key := fs.String("key", os.Getenv("VOICEMAILDETECTOR_KEY"), "API key, vd_…")
	path := fs.String("config", config.DefaultPath, "settings file")
	astConf := fs.String("asterisk-config", "/etc/asterisk", "Asterisk configuration directory")
	fs.Parse(args)
	if *key == "" {
		if old, err := config.Load(*path); err == nil && old.Key != "" {
			*key = old.Key
		} else {
			k, err := prompt("API key (from https://voicemaildetector.com/dashboard): ")
			if err != nil {
				return err
			}
			*key = k
		}
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	bin, _ = filepath.EvalSymlinks(bin)
	a := install.FindAsterisk(*astConf)
	fmt.Printf("Setting up Voicemail Detector %s for Asterisk %s\n", version, cmpOr(a.Version, "(not running)"))
	if err := install.Setup(install.Options{Key: *key, ConfigPath: *path, Binary: bin, Asterisk: a, Out: os.Stdout}); err != nil {
		return err
	}
	if _, err := serviceStatus(); err != nil {
		fmt.Printf("\nStart the service (%s serve), then check it with: voicemaildetector test\n", bin)
		return nil
	}
	fmt.Println("\nChecking with a recorded voicemail greeting:")
	if err := test(nil); err != nil {
		return err
	}
	fmt.Print(`
Ready. Use it in the dialplan in place of AMD(), with the same parameters:
  EAGI(voicemaildetector,2000,2000,1000,5000,120,50,4,256)
or let "voicemaildetector enable" replace every AMD() in extensions.conf.
`)
	return nil
}

func prompt(label string) (string, error) {
	fmt.Print(label)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return strings.TrimSpace(string(b)), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// test sends a recording through the local service as if it were a call.
func test(args []string) error {
	wav := sample.Machine
	expect := "MACHINE"
	if len(args) > 0 {
		b, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		wav, expect = b, ""
	}
	pcm, err := sample.PCM(wav)
	if err != nil {
		return err
	}
	c, err := net.DialTimeout("unix", socketPath(), time.Second)
	if err != nil {
		return fmt.Errorf("the service is not answering on %s: %w", socketPath(), err)
	}
	defer c.Close()
	start := time.Now()
	if err := bridge.WriteLine(c, bridge.Header{V: bridge.Version, Call: "test", Channel: "voicemaildetector test", DecisionTimeoutMs: eagi.DefaultDecisionTimeoutMs}); err != nil {
		return err
	}
	go func() {
		c.Write(pcm)
		c.(*net.UnixConn).CloseWrite()
	}()
	var r bridge.Result
	if err := bridge.ReadLine(bufio.NewReader(c), &r); err != nil {
		return fmt.Errorf("no answer from the service: %w", err)
	}
	fmt.Printf("  %s (%s) in %d ms\n", r.Status, r.Cause, time.Since(start).Milliseconds())
	if strings.HasPrefix(r.Cause, "ERROR-") {
		return fmt.Errorf("no verdict: %s", explain(r.Cause))
	}
	if expect != "" && r.Status != expect {
		return fmt.Errorf("expected %s for the sample greeting", expect)
	}
	return nil
}

func explain(cause string) string {
	switch cause {
	case "ERROR-KEY":
		return "the API key was refused; check key in " + config.DefaultPath
	case "ERROR-PAYMENT":
		return "the account has no calls left; buy a plan or credits at https://voicemaildetector.com/dashboard"
	case "ERROR-TOOMANYCALLS":
		return "the plan is at its limit of simultaneous calls"
	case "ERROR-UNAVAILABLE":
		return "the API could not be reached; check outbound HTTPS (port 443) to api.voicemaildetector.com"
	case "ERROR-TIMEOUT":
		return "the API took too long to answer"
	}
	return cause
}

func status([]string) error {
	st, err := serviceStatus()
	if err != nil {
		return err
	}
	fmt.Printf("version   %s\nup since  %s\napi       %s\ncalls     human %d, machine %d, unknown %d, failed %d\n",
		st.Version, st.Started.Format(time.RFC3339), strings.Join(st.API, " "),
		st.Calls["human"], st.Calls["machine"], st.Calls["unknown"], st.Calls["failed"])
	return nil
}

func serviceStatus() (bridge.Status, error) {
	var st bridge.Status
	c, err := net.DialTimeout("unix", socketPath(), time.Second)
	if err != nil {
		return st, fmt.Errorf("the service is not answering on %s: %w", socketPath(), err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if err := bridge.WriteLine(c, bridge.Header{V: bridge.Version, Op: "status"}); err != nil {
		return st, err
	}
	return st, bridge.ReadLine(bufio.NewReader(c), &st)
}

func doctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	astConf := fs.String("asterisk-config", "/etc/asterisk", "Asterisk configuration directory")
	fs.Parse(args)
	problems := 0
	check := func(ok bool, good, bad string) {
		if ok {
			fmt.Println("  ok   " + good)
		} else {
			fmt.Println("  FAIL " + bad)
			problems++
		}
	}
	fmt.Printf("voicemaildetector %s\n", version)
	a := install.FindAsterisk(*astConf)
	check(a.Version != "", "Asterisk "+a.Version+" is running", "Asterisk is not running, or this user cannot reach its console (try sudo)")
	link := filepath.Join(a.AGIDir, "voicemaildetector")
	_, err := os.Stat(link)
	check(err == nil, link+" is in place", link+" is missing: run setup")
	st, err := serviceStatus()
	check(err == nil, "the service answers on "+socketPath(), fmt.Sprint(err))
	if err == nil {
		ready := false
		for _, s := range st.API {
			ready = ready || s == "READY" || s == "IDLE"
		}
		check(ready, "connected to the API ("+strings.Join(st.API, " ")+")", "not connected to the API ("+strings.Join(st.API, " ")+"): check outbound HTTPS to api.voicemaildetector.com")
	}
	if b, err := os.ReadFile(filepath.Join(a.ConfigDir, "extensions.conf")); err == nil {
		_, ours := install.RestoreAMD(string(b))
		_, amd := install.ReplaceAMD(string(b))
		check(ours > 0, fmt.Sprintf("extensions.conf uses the connector on %d line(s)", ours), "extensions.conf does not use the connector yet: run enable, or write EAGI(voicemaildetector,…) yourself")
		if amd > 0 {
			fmt.Printf("  note %d line(s) still call AMD()\n", amd)
		}
	}
	if problems > 0 {
		return fmt.Errorf("%d problem(s) found", problems)
	}
	fmt.Println("All good.")
	return nil
}

func dialplan(args []string, enable bool) error {
	fs := flag.NewFlagSet("dialplan", flag.ExitOnError)
	file := fs.String("file", "/etc/asterisk/extensions.conf", "dialplan file to change")
	yes := fs.Bool("y", false, "change it without asking")
	fs.Parse(args)
	b, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	rewrite, from, to := install.ReplaceAMD, "AMD(", "EAGI(voicemaildetector,"
	if !enable {
		rewrite, from, to = install.RestoreAMD, "EAGI(voicemaildetector,", "AMD("
	}
	changed, n := rewrite(string(b))
	if n == 0 {
		fmt.Printf("Nothing to change in %s.\n", *file)
		return nil
	}
	fmt.Printf("%d line(s) in %s will change from %s… to %s…:\n", n, *file, from, to)
	old, upd := strings.Split(string(b), "\n"), strings.Split(changed, "\n")
	for i := range old {
		if old[i] != upd[i] {
			fmt.Printf("  - %s\n  + %s\n", strings.TrimSpace(old[i]), strings.TrimSpace(upd[i]))
		}
	}
	if !*yes {
		answer, err := prompt("Apply and reload the dialplan? [y/N] ")
		if err != nil || !strings.EqualFold(answer, "y") {
			return errors.New("nothing changed")
		}
	}
	backup := *file + ".before-voicemaildetector-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(backup, b, 0o640); err != nil {
		return err
	}
	info, _ := os.Stat(*file)
	if err := os.WriteFile(*file, []byte(changed), info.Mode()); err != nil {
		return err
	}
	fmt.Printf("Saved the previous file as %s.\n", backup)
	out, err := exec.Command("asterisk", "-rx", "dialplan reload").CombinedOutput()
	if err != nil {
		return fmt.Errorf("reload the dialplan yourself (asterisk -rx 'dialplan reload'): %v %s", err, bytes.TrimSpace(out))
	}
	fmt.Println("Dialplan reloaded.")
	return nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
