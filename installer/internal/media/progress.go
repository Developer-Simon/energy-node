package media

import (
	"bufio"
	"bytes"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Phase is a step of an imager write run.
type Phase string

const (
	PhasePrepare Phase = "prepare"
	PhaseWrite   Phase = "write"
	PhaseVerify  Phase = "verify"
	PhaseDone    Phase = "done"
	PhaseError   Phase = "error"
	// macOS: der Imager wartet auf das Recht, dann auf die Antwort des Dialogs.
	PhaseAuthorizing Phase = "authorizing"
	PhaseAuthorized  Phase = "authorized"
	PhaseDenied      Phase = "denied"
)

// Progress is one event read from the imager output.
type Progress struct {
	Phase   Phase
	Percent int
	Message string
}

var (
	imagerProgressRe = regexp.MustCompile(`^(Writing|Verifying): \[[^\]]*\]\s+(\d+)\s*%`)
	imagerIgnored    = []string{"Platform:", "Starting background", "CacheManager", "Optimal async", "FileOperations", "WARNING:"}
	vtCSIRe          = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	vtOSCRe          = regexp.MustCompile(`\x1b\][^\x07]*\x07`)
	gluedSentenceRe  = regexp.MustCompile(`([.:!?])(\p{Lu}\p{Ll})`)
	gluedPleaseRe    = regexp.MustCompile(`(\p{Ll})(Please )`)
)

// maxErrorMessage begrenzt die Fehlermeldung in Zeichen.
const maxErrorMessage = 600

// stripVT removes the terminal control sequences (CSI and OSC) that the Windows
// console writes into the imager output.
func stripVT(s string) string {
	return vtOSCRe.ReplaceAllString(vtCSIRe.ReplaceAllString(s, ""), "")
}

// splitLines splits on both \r and \n, so progress updates that overwrite a line count as lines.
func splitLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// ParseImagerOutput reads the imager output line by line (\r and \n both separate lines,
// control sequences are removed) and calls emit for every recognized line. The lines
// after an error belong to its message: each of them emits the longer error again.
func ParseImagerOutput(r io.Reader, emit func(Progress)) error {
	sc := bufio.NewScanner(r)
	sc.Split(splitLines)
	message := ""
	for sc.Scan() {
		raw := stripVT(sc.Text())
		if strings.TrimSpace(raw) == "" {
			continue
		}
		p, ok := parseImagerLine(raw)
		if ok && (message == "" || p.Phase != PhasePrepare) {
			if p.Phase == PhaseError {
				message = tidyMessage(p.Message)
				p.Message = message
			}
			emit(p)
			continue
		}
		if message != "" && continuesError(raw) {
			message = tidyMessage(message + " " + strings.TrimSpace(raw))
			emit(Progress{Phase: PhaseError, Message: message})
		}
	}
	return sc.Err()
}

// continuesError reports whether a line after an error is part of its message.
func continuesError(raw string) bool {
	line := strings.TrimSpace(raw)
	if strings.HasPrefix(line, "job process") {
		return false
	}
	for _, prefix := range imagerIgnored {
		if strings.HasPrefix(line, prefix) {
			return false
		}
	}
	return true
}

// tidyMessage puts back the spaces the imager drops between sentences and cuts
// the message to maxErrorMessage characters.
func tidyMessage(s string) string {
	s = gluedSentenceRe.ReplaceAllString(s, "$1 $2")
	s = gluedPleaseRe.ReplaceAllString(s, "$1 $2")
	if r := []rune(s); len(r) > maxErrorMessage {
		s = string(r[:maxErrorMessage])
	}
	return s
}

// parseImagerLine classifies one output line. raw keeps its indentation, because
// indented lines are the preparation steps.
func parseImagerLine(raw string) (Progress, bool) {
	line := strings.TrimSpace(raw)
	if m := imagerProgressRe.FindStringSubmatch(line); m != nil {
		n, _ := strconv.Atoi(m[2])
		phase := PhaseWrite
		if m[1] == "Verifying" {
			phase = PhaseVerify
		}
		return Progress{Phase: phase, Percent: n}, true
	}
	if strings.HasPrefix(line, "Write successful.") {
		return Progress{Phase: PhaseDone}, true
	}
	for _, prefix := range []string{"Error:", "ERROR:"} {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			return Progress{Phase: PhaseError, Message: strings.TrimSpace(rest)}, true
		}
	}
	switch {
	case strings.HasPrefix(line, "Device path detected, using macOS authorization"):
		return Progress{Phase: PhaseAuthorizing}, true
	case strings.HasPrefix(line, "Successfully opened device"):
		return Progress{Phase: PhaseAuthorized}, true
	case strings.HasPrefix(line, "Authorization cancelled by user"):
		return Progress{Phase: PhaseDenied}, true
	}
	for _, prefix := range imagerIgnored {
		if strings.HasPrefix(line, prefix) {
			return Progress{}, false
		}
	}
	if strings.HasPrefix(raw, "  ") {
		return Progress{Phase: PhasePrepare, Message: line}, true
	}
	return Progress{}, false
}
