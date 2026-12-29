// Package names makes file names a file system takes: 255 bytes at most, which is 85 Chinese or
// Japanese characters.
package names

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	longest = 255
	// extMax is the longest ending taken for an extension, kept when a name is cut.
	extMax = 16
	// Downloaded is the longest name of a file of a torrent: aria2 adds an ending of its own to it.
	Downloaded = 240
)

func split(name string) (base, ext string) {
	if ext = path.Ext(name); len(ext) > extMax || ext == name {
		ext = ""
	}
	return strings.TrimSuffix(name, ext), ext
}

// cut is at most n bytes of s, between characters.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimRight(s[:n], " .")
}

// Fit cuts a name longer than n bytes, keeping its extension.
func Fit(name string, n int) string {
	if len(name) <= n {
		return name
	}
	base, ext := split(name)
	return cut(base, n-len(ext)) + ext
}

// Distinct cuts a name longer than a file system takes, telling it from others cut alike: names that
// differ only in their extensions (a song and its lyrics) go on doing so.
func Distinct(name string) string { return distinct(name, longest) }

func distinct(name string, n int) string {
	if len(name) <= n {
		return name
	}
	base, ext := split(name)
	sum := sha256.Sum256([]byte(base))
	return cut(base, n-extMax-9) + "~" + hex.EncodeToString(sum[:4]) + ext
}

// DistinctPath is Distinct for each name of a path with slashes.
func DistinctPath(p string) string { return DistinctPathIn(p, longest) }

// DistinctPathIn is DistinctPath for names of n bytes at most: shorter than a file system takes,
// for a program that adds an ending of its own.
func DistinctPathIn(p string, n int) string {
	if len(p) <= n {
		return p
	}
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = distinct(parts[i], n)
	}
	return strings.Join(parts, "/")
}
