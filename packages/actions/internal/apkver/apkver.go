// Package apkver compares Alpine package versions the way apk does:
// numbers, an optional letter, suffixes, then the -rN revision.
package apkver

import (
	"strings"
)

// Suffix ranks; no suffix sits between rc and cvs.
var suffixRank = map[string]int{
	"alpha": 0, "beta": 1, "pre": 2, "rc": 3,
	"cvs": 5, "svn": 6, "git": 7, "hg": 8, "p": 9,
}

const noSuffix = 4

type suffix struct {
	rank int
	num  string
}

type version struct {
	nums     []string
	letter   byte
	suffixes []suffix
	rev      string
}

func parse(s string) version {
	var v version
	if i := strings.LastIndex(s, "-r"); i >= 0 && digits(s[i+2:]) {
		v.rev, s = s[i+2:], s[:i]
	}
	if i := strings.IndexByte(s, '~'); i >= 0 {
		s = s[:i]
	}
	main, rest, _ := strings.Cut(s, "_")
	if n := len(main); n > 0 && main[n-1] >= 'a' && main[n-1] <= 'z' {
		v.letter, main = main[n-1], main[:n-1]
	}
	v.nums = strings.Split(main, ".")
	if rest != "" {
		for part := range strings.SplitSeq(rest, "_") {
			name := strings.TrimRight(part, "0123456789")
			rank, ok := suffixRank[name]
			if !ok {
				rank = noSuffix
			}
			v.suffixes = append(v.suffixes, suffix{rank, part[len(name):]})
		}
	}
	return v
}

func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// cmpNum compares decimal strings of any length.
func cmpNum(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// Compare returns -1, 0 or 1 as a is older than, the same as or newer than b.
func Compare(a, b string) int {
	va, vb := parse(a), parse(b)
	for i := range max(len(va.nums), len(vb.nums)) {
		if i >= len(va.nums) {
			return -1
		}
		if i >= len(vb.nums) {
			return 1
		}
		if c := cmpNum(va.nums[i], vb.nums[i]); c != 0 {
			return c
		}
	}
	if va.letter != vb.letter {
		if va.letter < vb.letter {
			return -1
		}
		return 1
	}
	for i := range max(len(va.suffixes), len(vb.suffixes)) {
		sa, sb := suffix{rank: noSuffix}, suffix{rank: noSuffix}
		if i < len(va.suffixes) {
			sa = va.suffixes[i]
		}
		if i < len(vb.suffixes) {
			sb = vb.suffixes[i]
		}
		if sa.rank != sb.rank {
			if sa.rank < sb.rank {
				return -1
			}
			return 1
		}
		if c := cmpNum(sa.num, sb.num); c != 0 {
			return c
		}
	}
	return cmpNum(va.rev, vb.rev)
}
