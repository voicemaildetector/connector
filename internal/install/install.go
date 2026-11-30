// Package install sets the connector up next to Asterisk and checks that it works.
package install

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

// Asterisk is what setup needs to know about the local Asterisk.
type Asterisk struct {
	ConfigDir string
	AGIDir    string
	// Group is the group Asterisk runs as; the socket is shared with it.
	Group   string
	Version string
}

// FindAsterisk reads asterisk.conf for the AGI directory and the user Asterisk runs as.
func FindAsterisk(configDir string) Asterisk {
	a := Asterisk{ConfigDir: configDir, AGIDir: "/var/lib/asterisk/agi-bin", Group: "asterisk"}
	if f, err := os.Open(filepath.Join(configDir, "asterisk.conf")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(strings.SplitN(sc.Text(), ";", 2)[0])
			name, value, ok := strings.Cut(line, "=>")
			if !ok {
				name, value, ok = strings.Cut(line, "=")
			}
			if !ok {
				continue
			}
			switch strings.TrimSpace(name) {
			case "astagidir":
				a.AGIDir = strings.TrimSpace(value)
			case "rungroup":
				a.Group = strings.TrimSpace(value)
			case "runuser":
				if a.Group == "asterisk" {
					a.Group = strings.TrimSpace(value)
				}
			}
		}
	}
	if _, err := user.LookupGroup(a.Group); err != nil {
		a.Group = "root"
	}
	a.Version = asteriskVersion()
	return a
}

func asteriskVersion() string {
	out, err := exec.Command("asterisk", "-rx", "core show version").Output()
	if err != nil || !bytes.HasPrefix(out, []byte("Asterisk")) {
		out, err = exec.Command("asterisk", "-V").Output()
		if err != nil {
			return ""
		}
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		return ""
	}
	return f[1]
}

// Options for Setup.
type Options struct {
	Key        string
	ConfigPath string
	Binary     string
	Asterisk   Asterisk
	Out        io.Writer
}

const serviceUser = "voicemaildetector"

// Setup writes the settings, installs the service and links the dialplan helper.
func Setup(o Options) error {
	step := func(format string, a ...any) { fmt.Fprintf(o.Out, "  "+format+"\n", a...) }
	if os.Geteuid() != 0 {
		return errors.New("setup needs root: run it with sudo")
	}
	if !strings.HasPrefix(o.Key, "vd_") {
		return errors.New("the API key starts with vd_; copy it from https://voicemaildetector.com/dashboard")
	}
	if _, err := user.Lookup(serviceUser); err != nil {
		if err := run("useradd", "--system", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/sbin/nologin", serviceUser); err != nil {
			return fmt.Errorf("creating user %s: %w", serviceUser, err)
		}
		step("created system user %s", serviceUser)
	}
	if err := writeConfig(o.ConfigPath, o.Key); err != nil {
		return err
	}
	step("wrote %s, readable only by root and %s", o.ConfigPath, serviceUser)

	link := filepath.Join(o.Asterisk.AGIDir, "voicemaildetector")
	if err := os.MkdirAll(o.Asterisk.AGIDir, 0o755); err != nil {
		return err
	}
	os.Remove(link)
	if err := os.Symlink(o.Binary, link); err != nil {
		return err
	}
	step("linked %s -> %s", link, o.Binary)

	if !systemdRunning() {
		step("no systemd here: start the service yourself with %q", o.Binary+" serve")
		return nil
	}
	units := map[string]string{
		"/etc/systemd/system/voicemaildetector.socket":  socketUnit(o.Asterisk.Group),
		"/etc/systemd/system/voicemaildetector.service": serviceUnit(o.Binary, o.ConfigPath),
	}
	for path, body := range units {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return err
		}
	}
	for _, args := range [][]string{
		{"daemon-reload"},
		{"enable", "voicemaildetector.socket", "voicemaildetector.service"},
		{"restart", "voicemaildetector.socket"},
		{"restart", "voicemaildetector.service"},
	} {
		if err := run("systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
		}
	}
	step("started voicemaildetector.service; the socket is shared with group %s", o.Asterisk.Group)
	time.Sleep(500 * time.Millisecond)
	return nil
}

// systemdRunning tells whether systemd manages this host, the way sd_booted does: having
// systemctl installed is not enough, as in many containers.
func systemdRunning() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

func writeConfig(path, key string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body := "# Voicemail Detector connector. See https://voicemaildetector.com/docs/asterisk\n" +
		"key = " + key + "\n" +
		"# Status when no verdict could be had (API down, no balance, plan at its limit): NOTSURE, HUMAN or MACHINE.\n" +
		"on_error = NOTSURE\n"
	if old, err := os.ReadFile(path); err == nil {
		body = replaceKey(string(old), key)
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(body), 0o640); err != nil {
		return err
	}
	if u, err := user.Lookup(serviceUser); err == nil {
		var gid int
		fmt.Sscan(u.Gid, &gid)
		if err := os.Chown(tmp, 0, gid); err != nil {
			return err
		}
	}
	return os.Rename(tmp, path)
}

// replaceKey keeps an existing settings file and only changes its key.
func replaceKey(config, key string) string {
	lines := strings.Split(config, "\n")
	for i, l := range lines {
		if name, _, ok := strings.Cut(l, "="); ok && strings.TrimSpace(name) == "key" {
			lines[i] = "key = " + key
			return strings.Join(lines, "\n")
		}
	}
	return "key = " + key + "\n" + config
}

func socketUnit(group string) string {
	return `[Unit]
Description=Voicemail Detector connector socket

[Socket]
ListenStream=/run/voicemaildetector/agi.sock
SocketMode=0660
SocketGroup=` + group + `
DirectoryMode=0755

[Install]
WantedBy=sockets.target
`
}

func serviceUnit(binary, config string) string {
	return `[Unit]
Description=Voicemail Detector connector
Documentation=https://voicemaildetector.com/docs/asterisk
Requires=voicemaildetector.socket
After=network-online.target voicemaildetector.socket
Wants=network-online.target

[Service]
ExecStart=` + binary + ` serve -config ` + config + `
User=` + serviceUser + `
Group=` + serviceUser + `
Restart=always
RestartSec=1
TimeoutStopSec=40
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=full
ProtectHome=yes

[Install]
WantedBy=multi-user.target
`
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}
