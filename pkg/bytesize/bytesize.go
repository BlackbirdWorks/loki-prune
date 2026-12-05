// Package bytesize provides zero-allocation parsing and formatting of human-friendly byte strings.
package bytesize

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

var (
	// ErrInvalidFormat is returned when a byte size string is empty or contains non-alphanumeric syntax.
	ErrInvalidFormat = errors.New("invalid size format")
	// ErrUnknownUnit is returned when the byte unit is unrecognized.
	ErrUnknownUnit = errors.New("unknown unit")
)

const (
	// Byte represents 1 byte.
	Byte = 1
	// Kilo represents 1,000 bytes.
	Kilo = 1000
	// Kibi represents 1,024 bytes.
	Kibi = 1024
	// Mega represents 1,000,000 bytes.
	Mega = Kilo * 1000
	// Mebi represents 1,048,576 bytes.
	Mebi = Kibi * 1024
	// Giga represents 1,000,000,000 bytes.
	Giga = Mega * 1000
	// Gibi represents 1,073,741,824 bytes.
	Gibi = Mebi * 1024
	// Tera represents 1,000,000,000,000 bytes.
	Tera = Giga * 1000
	// Tebi represents 1,099,511,627,776 bytes.
	Tebi = Gibi * 1024
	// Peta represents 1,000,000,000,000,000 bytes.
	Peta = Tera * 1000
	// Pebi represents 1,125,899,906,842,624 bytes.
	Pebi = Tebi * 1024

	base10        = 10
	bitSize64     = 64
	unitLen1      = 1
	unitLen2      = 2
	unitLen3      = 3
	asciiLowerBit = 0x20
	formatScale   = 100
)

// Parse converts a human-readable size string (e.g. "48GB", "500MiB", "10.5KB") into bytes.
func Parse(s string) (int64, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, fmt.Errorf("%w: %q", ErrInvalidFormat, s)
	}

	i, intVal, fastInt := scanNumberPrefix(trimmed)
	if i == 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidFormat, s)
	}

	unitStr := strings.TrimSpace(trimmed[i:])
	if !validateUnitString(unitStr) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidFormat, s)
	}

	mult, err := multiplier(unitStr)
	if err != nil {
		return 0, err
	}

	if fastInt {
		intMult := int64(mult)
		if intVal > math.MaxInt64/intMult {
			return 0, fmt.Errorf("%w: overflow: %q", ErrInvalidFormat, s)
		}

		return intVal * intMult, nil
	}

	val, parseErr := strconv.ParseFloat(trimmed[:i], bitSize64)
	if parseErr != nil {
		return 0, fmt.Errorf("%w: %q: %w", ErrInvalidFormat, trimmed[:i], parseErr)
	}

	product := val * mult
	if math.IsNaN(product) || math.IsInf(product, 0) || product >= float64(math.MaxInt64) {
		return 0, fmt.Errorf("%w: overflow: %q", ErrInvalidFormat, s)
	}

	return int64(product), nil
}

func scanNumberPrefix(trimmed string) (int, int64, bool) {
	i := 0
	hasDot := false
	var intVal int64
	intOverflow := false

	for i < len(trimmed) {
		c := trimmed[i]
		switch {
		case c >= '0' && c <= '9':
			if !hasDot && !intOverflow {
				d := int64(c - '0')
				if intVal > (math.MaxInt64-d)/base10 {
					intOverflow = true
				} else {
					intVal = intVal*base10 + d
				}
			}
			i++
		case c == '.' && !hasDot:
			hasDot = true
			i++
		default:
			return i, intVal, !hasDot && !intOverflow
		}
	}

	return i, intVal, !hasDot && !intOverflow
}

func validateUnitString(unitStr string) bool {
	for j := range len(unitStr) {
		c := unitStr[j]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}

	return true
}

func multiplier(unit string) (float64, error) {
	switch len(unit) {
	case 0:
		return 1, nil
	case unitLen1:
		return singleCharMultiplier(unit[0])
	case unitLen2:
		return twoCharMultiplier(unit)
	case unitLen3:
		return threeCharMultiplier(unit)
	default:
		return 0, fmt.Errorf("%w: %q", ErrUnknownUnit, unit)
	}
}

func singleCharMultiplier(c byte) (float64, error) {
	switch c {
	case 'b', 'B':
		return Byte, nil
	case 'k', 'K':
		return Kilo, nil
	case 'm', 'M':
		return Mega, nil
	case 'g', 'G':
		return Giga, nil
	case 't', 'T':
		return Tera, nil
	default:
		return 0, fmt.Errorf("%w: %q", ErrUnknownUnit, string(c))
	}
}

func twoCharMultiplier(unit string) (float64, error) {
	b0 := unit[0] | asciiLowerBit
	b1 := unit[1] | asciiLowerBit
	if b1 == 'b' {
		switch b0 {
		case 'k':
			return Kilo, nil
		case 'm':
			return Mega, nil
		case 'g':
			return Giga, nil
		case 't':
			return Tera, nil
		}
	}

	return 0, fmt.Errorf("%w: %q", ErrUnknownUnit, unit)
}

func threeCharMultiplier(unit string) (float64, error) {
	b0 := unit[0] | asciiLowerBit
	b1 := unit[1] | asciiLowerBit
	b2 := unit[2] | asciiLowerBit
	if b1 == 'i' && b2 == 'b' {
		switch b0 {
		case 'k':
			return Kibi, nil
		case 'm':
			return Mebi, nil
		case 'g':
			return Gibi, nil
		case 't':
			return Tebi, nil
		}
	}

	return 0, fmt.Errorf("%w: %q", ErrUnknownUnit, unit)
}

// Format formats a raw byte count into a human-friendly string (e.g. "48.25 GiB").
func Format(bytes int64) string {
	if bytes < Kibi {
		var buf [24]byte
		b := strconv.AppendInt(buf[:0], bytes, base10)
		b = append(b, ' ', 'B')

		return string(b)
	}
	div, exp := int64(Kibi), 0
	for n := bytes / Kibi; n >= Kibi; n /= Kibi {
		div *= Kibi
		exp++
	}

	rounded := int64(math.Round(float64(bytes) * float64(formatScale) / float64(div)))
	whole := rounded / formatScale
	frac := rounded % formatScale

	var buf [32]byte
	b := strconv.AppendInt(buf[:0], whole, base10)
	b = append(b, '.', byte('0'+frac/base10), byte('0'+frac%base10), ' ', "KMGTPE"[exp], 'i', 'B')

	return string(b)
}
