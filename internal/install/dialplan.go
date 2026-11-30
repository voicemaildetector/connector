package install

import (
	"regexp"
	"strings"
)

// The application part of a dialplan line: "exten => 8369,n," or "same => n," then the call.
var (
	amdCall = regexp.MustCompile(`^(\s*(?:exten\s*=>\s*[^,]+,[^,]+|same\s*=>\s*[^,]+),\s*)AMD\(([^)]*)\)`)
	ourCall = regexp.MustCompile(`^(\s*(?:exten\s*=>\s*[^,]+,[^,]+|same\s*=>\s*[^,]+),\s*)EAGI\(voicemaildetector(?:,([^)]*))?\)`)
)

// ReplaceAMD turns every AMD(…) call in a dialplan into EAGI(voicemaildetector,…) with the same
// parameters, and returns the new text and how many lines changed. Comments are left alone.
func ReplaceAMD(dialplan string) (string, int) {
	return rewrite(dialplan, amdCall, func(prefix, args string) string {
		if args == "" {
			return prefix + "EAGI(voicemaildetector)"
		}
		return prefix + "EAGI(voicemaildetector," + args + ")"
	})
}

// RestoreAMD undoes ReplaceAMD.
func RestoreAMD(dialplan string) (string, int) {
	return rewrite(dialplan, ourCall, func(prefix, args string) string {
		return prefix + "AMD(" + args + ")"
	})
}

func rewrite(dialplan string, re *regexp.Regexp, call func(prefix, args string) string) (string, int) {
	lines := strings.SplitAfter(dialplan, "\n")
	n := 0
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), ";") {
			continue
		}
		m := re.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		args := ""
		if m[4] >= 0 {
			args = line[m[4]:m[5]]
		}
		lines[i] = call(line[m[2]:m[3]], args) + line[m[1]:]
		n++
	}
	return strings.Join(lines, ""), n
}
