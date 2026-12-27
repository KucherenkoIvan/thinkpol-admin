package setup

import (
	"errors"
	"strings"
	"unicode"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

func isShell(err error, kind ports.ShellErrorKind) bool {
	var shell *ports.ShellError
	return errors.As(err, &shell) && shell.Kind == kind
}

// saysError is an error in one line.
func saysError(err error) string {
	var refusal *domain.Refusal
	var failure *domain.Failure
	switch err = ports.Meant(err); {
	case errors.As(err, &refusal):
		return line(refusal.Reason)
	case errors.As(err, &failure):
		return line(failure.Reason)
	case isShell(err, ports.NotReached) && line(err.Error()) == string(ports.NotReached):
		return "connection lost"
	}
	return line(err.Error())
}

const longestLine = 100

// line is text from another machine as the page may show it.
func line(text string) string {
	text = strings.TrimSpace(text)
	text = text[strings.LastIndexByte(text, '\n')+1:]
	for _, command := range []string{"config allow", "config init", "service install", "node keys", "camouflage check"} {
		text = strings.TrimPrefix(text, "thinkpol "+command+": ")
	}
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text)
	if runes := []rune(text); len(runes) > longestLine {
		text = string(runes[:longestLine]) + "…"
	}
	return text
}
