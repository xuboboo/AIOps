package main

import (
	"strings"
	"unicode/utf8"
)

const maxCommandBytes = 8192

// lineTracker reconstructs the text of a submitted shell line from the PTY's
// keyboard stream. It is deliberately best-effort: arrow-key history and tab
// completion are consumed as escape sequences, while the complete raw input
// and output stream is still retained by the terminal recorder.
type lineTracker struct {
	line  []byte
	state inputState
}

type inputState uint8

const (
	inputNormal inputState = iota
	inputEsc
	inputCSI
	inputSS3
	inputOSC
	inputOSCEsc
)

const trackedCommandLimit = maxCommandBytes + 1

func (l *lineTracker) Feed(data []byte) {
	for _, b := range data {
		switch l.state {
		case inputEsc:
			switch b {
			case '[':
				l.state = inputCSI
			case 'O':
				l.state = inputSS3
			case ']':
				l.state = inputOSC
			default:
				l.state = inputNormal
			}
		case inputCSI:
			if b >= 0x40 && b <= 0x7e {
				l.state = inputNormal
			}
		case inputSS3:
			l.state = inputNormal
		case inputOSC:
			if b == 0x07 {
				l.state = inputNormal
			} else if b == 0x1b {
				l.state = inputOSCEsc
			}
		case inputOSCEsc:
			if b == '\\' {
				l.state = inputNormal
			} else {
				l.state = inputOSC
			}
		default:
			switch b {
			case 0x1b:
				l.state = inputEsc
			case 0x08, 0x7f:
				l.backspace()
			case 0x03, 0x15: // Ctrl+C / Ctrl+U: cancel or clear the line
				l.line = l.line[:0]
			case 0x17: // Ctrl+W
				l.killWord()
			case '\t':
				// Completion changes the line without sending the completed
				// bytes to this tracker; the raw keyboard stream still has them.
			default:
				if b >= 0x20 && b != 0x7f && len(l.line) < trackedCommandLimit {
					l.line = append(l.line, b)
				}
			}
		}
	}
}

func (l *lineTracker) backspace() {
	if len(l.line) == 0 {
		return
	}
	_, size := utf8.DecodeLastRune(l.line)
	l.line = l.line[:len(l.line)-size]
}

func (l *lineTracker) killWord() {
	for len(l.line) > 0 && (l.line[len(l.line)-1] == ' ' || l.line[len(l.line)-1] == '\t') {
		l.line = l.line[:len(l.line)-1]
	}
	for len(l.line) > 0 && l.line[len(l.line)-1] != ' ' && l.line[len(l.line)-1] != '\t' {
		l.backspace()
	}
}

func (l *lineTracker) Value() string { return strings.TrimSpace(string(l.line)) }
func (l *lineTracker) TooLong() bool { return len(l.line) > maxCommandBytes }
func (l *lineTracker) Reset()        { l.line = l.line[:0]; l.state = inputNormal }
