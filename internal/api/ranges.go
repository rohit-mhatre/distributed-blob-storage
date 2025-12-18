package api

import (
	"fmt"
	"strconv"
	"strings"
)

// Range represents a byte range request
type Range struct {
	Start int64
	End   int64
}

// ParseRangeHeader parses the Range header from an HTTP request
// Supports formats like: bytes=0-499, bytes=500-999, bytes=-500, bytes=9500-
func ParseRangeHeader(rangeHeader string, contentLength int64) ([]Range, error) {
	if rangeHeader == "" {
		return nil, nil
	}

	// Check if it's a bytes range
	if !strings.HasPrefix(rangeHeader, "bytes=") {
		return nil, fmt.Errorf("unsupported range unit")
	}

	rangeSpec := strings.TrimPrefix(rangeHeader, "bytes=")
	ranges := strings.Split(rangeSpec, ",")
	result := make([]Range, 0, len(ranges))

	for _, r := range ranges {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}

		// Handle different range formats
		if strings.HasPrefix(r, "-") {
			// Suffix range: bytes=-500 means last 500 bytes
			suffix, err := strconv.ParseInt(r[1:], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid suffix range: %s", r)
			}
			if suffix > contentLength {
				suffix = contentLength
			}
			result = append(result, Range{
				Start: contentLength - suffix,
				End:   contentLength - 1,
			})
		} else if strings.HasSuffix(r, "-") {
			// Start range: bytes=9500- means from byte 9500 to end
			start, err := strconv.ParseInt(strings.TrimSuffix(r, "-"), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid start range: %s", r)
			}
			if start < 0 {
				return nil, fmt.Errorf("invalid start range: %s", r)
			}
			if start >= contentLength {
				// Range unsatisfiable
				return nil, fmt.Errorf("range not satisfiable")
			}
			result = append(result, Range{
				Start: start,
				End:   contentLength - 1,
			})
		} else {
			// Full range: bytes=0-499
			parts := strings.Split(r, "-")
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid range format: %s", r)
			}

			start, err := strconv.ParseInt(parts[0], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid start in range: %s", r)
			}

			end, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid end in range: %s", r)
			}

			if start < 0 || end < 0 || start > end {
				return nil, fmt.Errorf("invalid range: %s", r)
			}

			if start >= contentLength {
				// Range unsatisfiable
				return nil, fmt.Errorf("range not satisfiable")
			}

			if end >= contentLength {
				end = contentLength - 1
			}

			result = append(result, Range{
				Start: start,
				End:   end,
			})
		}
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("no valid ranges found")
	}

	return result, nil
}

// FormatContentRange formats a Content-Range header value
func FormatContentRange(start, end, total int64) string {
	return fmt.Sprintf("bytes %d-%d/%d", start, end, total)
}

// ValidateRange validates that a range is within content bounds
func ValidateRange(r Range, contentLength int64) error {
	if r.Start < 0 || r.End < 0 {
		return fmt.Errorf("range start and end must be non-negative")
	}
	if r.Start > r.End {
		return fmt.Errorf("range start must be <= end")
	}
	if r.Start >= contentLength {
		return fmt.Errorf("range start exceeds content length")
	}
	if r.End >= contentLength {
		// Allow end to be adjusted to content length - 1
		r.End = contentLength - 1
	}
	return nil
}

