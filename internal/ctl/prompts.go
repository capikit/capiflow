package ctl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// What a command asks the person who typed it, and what it reads from
// standard input.

// terminal is where a question is asked: standard input when it is a
// terminal. Tests replace it.
var terminal = func() (io.Reader, bool) {
	return os.Stdin, term.IsTerminal(int(os.Stdin.Fd()))
}

// confirm asks a yes/no question on the terminal. Without a terminal it
// refuses, unless yes is set (--yes).
func confirm(yes bool, question string) error {
	if yes {
		return nil
	}
	in, ok := terminal()
	if !ok {
		return errors.New("there is no terminal to confirm on: add --yes to go ahead")
	}
	fmt.Fprintf(stderr, "%s [y/N] ", question)
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errors.New("cancelled: nothing was changed")
}

// confirmDelete asks the user to type the name of what is about to be
// deleted, unless yes is set.
func confirmDelete(yes bool, what, name string) error {
	if yes {
		return nil
	}
	if connected != nil {
		connected.announceTarget(true)
	}
	in, ok := terminal()
	if !ok {
		return errors.New("add --yes to delete without a terminal to confirm on")
	}
	fmt.Fprintf(stderr, "This deletes %s %q for good. Type its name to go on: ", what, name)
	line, _ := bufio.NewReader(in).ReadString('\n')
	if strings.TrimSpace(line) != name {
		return errors.New("nothing was deleted")
	}
	return nil
}

// errNoTerminal is what readHidden answers when there is nobody to ask.
var errNoTerminal = errors.New("there is no terminal to ask on")

// readHidden asks for a secret on the terminal, without showing what is
// typed. Tests replace it.
var readHidden = func(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errNoTerminal
	}
	fmt.Fprint(stderr, prompt+": ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(stderr)
	return string(b), err
}

// askSecret asks for a secret without showing what is typed. instead says how
// to give it where there is nobody to ask.
func askSecret(what, instead string) (string, error) {
	secret, err := readHidden(what)
	switch {
	case errors.Is(err, errNoTerminal):
		return "", fmt.Errorf("%w for the %s: %s", err, what, instead)
	case err == nil && secret == "":
		err = fmt.Errorf("no %s was typed: nothing was changed", what)
	}
	return secret, err
}

// pipedSecret reads a secret from standard input: a file or what another
// command prints, or what is typed when it is a terminal.
func pipedSecret(what string) (string, error) {
	secret, err := readHidden(what)
	if errors.Is(err, errNoTerminal) {
		var data []byte
		data, err = readStdin()
		secret = strings.TrimRight(string(data), "\r\n")
	}
	if err == nil && secret == "" {
		err = fmt.Errorf("standard input has no %s in it", what)
	}
	return secret, err
}

// readLine asks for a value on the terminal, which shows what is typed.
func readLine(prompt string) (string, error) {
	in, ok := terminal()
	if !ok {
		return "", errNoTerminal
	}
	fmt.Fprintf(stderr, "%s: ", prompt)
	line, err := bufio.NewReader(in).ReadString('\n')
	if line = strings.TrimSpace(line); line != "" {
		err = nil // the last line of what a test types has no end
	}
	return line, err
}

// maxInput is the most a command takes from standard input.
const maxInput = 8 << 20

// readStdin reads standard input to its end. More than the most it takes is
// an error: half of it must not pass for the whole.
func readStdin() ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(os.Stdin, maxInput+1))
	if err != nil {
		return nil, fmt.Errorf("read standard input: %w", err)
	}
	if len(b) > maxInput {
		return nil, fmt.Errorf("standard input has more than %d MB, the most this command takes", maxInput>>20)
	}
	return b, nil
}

// readInput reads a file, or standard input for "-".
func readInput(name string) ([]byte, error) {
	if name == "-" {
		return readStdin()
	}
	return os.ReadFile(name)
}
