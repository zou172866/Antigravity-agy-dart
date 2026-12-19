package update

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var ErrInvalidSemVer = errors.New("update: invalid semantic version")

type SemVer struct {
	Major int
	Minor int
	Patch int
	Pre   []string
	Raw   string
}

func ParseSemVer(s string) (SemVer, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return SemVer{}, ErrInvalidSemVer
	}
	trimmed := strings.TrimPrefix(raw, "v")
	if idx := strings.IndexByte(trimmed, '+'); idx >= 0 {
		trimmed = trimmed[:idx]
	}

	var prePart string
	if idx := strings.IndexByte(trimmed, '-'); idx >= 0 {
		prePart = trimmed[idx+1:]
		trimmed = trimmed[:idx]
		if prePart == "" {
			return SemVer{}, ErrInvalidSemVer
		}
	}

	core := strings.Split(trimmed, ".")
	if len(core) != 3 {
		return SemVer{}, ErrInvalidSemVer
	}
	nums := make([]int, 3)
	for i, part := range core {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return SemVer{}, ErrInvalidSemVer
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return SemVer{}, ErrInvalidSemVer
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return SemVer{}, ErrInvalidSemVer
		}
		nums[i] = n
	}

	var pre []string
	if prePart != "" {
		pre = strings.Split(prePart, ".")
		for _, id := range pre {
			if id == "" {
				return SemVer{}, ErrInvalidSemVer
			}
			for _, r := range id {
				if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-') {
					return SemVer{}, ErrInvalidSemVer
				}
			}
		}
	}

	return SemVer{
		Major: nums[0],
		Minor: nums[1],
		Patch: nums[2],
		Pre:   pre,
		Raw:   raw,
	}, nil
}

func (v SemVer) String() string {
	base := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if len(v.Pre) > 0 {
		return base + "-" + strings.Join(v.Pre, ".")
	}
	return base
}

func (v SemVer) Compare(other SemVer) int {
	if v.Major != other.Major {
		return cmpInt(v.Major, other.Major)
	}
	if v.Minor != other.Minor {
		return cmpInt(v.Minor, other.Minor)
	}
	if v.Patch != other.Patch {
		return cmpInt(v.Patch, other.Patch)
	}
	if len(v.Pre) == 0 && len(other.Pre) == 0 {
		return 0
	}
	if len(v.Pre) == 0 {
		return 1
	}
	if len(other.Pre) == 0 {
		return -1
	}
	n := len(v.Pre)
	if len(other.Pre) < n {
		n = len(other.Pre)
	}
	for i := 0; i < n; i++ {
		a, b := v.Pre[i], other.Pre[i]
		if a == b {
			continue
		}
		aNum, aIsNum := parseDigits(a)
		bNum, bIsNum := parseDigits(b)
		switch {
		case aIsNum && bIsNum:
			return cmpInt(aNum, bNum)
		case aIsNum:
			return -1
		case bIsNum:
			return 1
		default:
			if a < b {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(v.Pre), len(other.Pre))
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func parseDigits(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}
