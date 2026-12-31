#!/bin/sh
# Stands in for the command-line tool of a provider: writes down how it was
# started, what it was given and the files it can read.
{
	echo "== run"
	for a in "$@"; do echo "arg $a"; done
	env | grep -v '^\(_\|SHLVL\|OLDPWD\|PWD\)=' | sort | sed 's/^/env /'
	case "$PWD" in "$HOME"/*)
		echo "dir $PWD"
		find . -type f | sort | while read -r f; do echo "file $f"; cat "$f"; echo; done ;;
	esac
	for a in "$@"; do
		if [ -f "$a" ]; then echo "file $a"; cat "$a"; echo; fi
	done
} >> "$HOME/seen"
