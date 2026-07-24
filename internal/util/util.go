// Package util holds tiny helpers shared across services.
package util

import (
	"crypto/rand"
	"fmt"
	"time"
)

// UUID returns a random RFC 4122 version-4 UUID string.
func UUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// NowISO returns the current UTC time as an RFC3339 nanosecond string.
// Stored as text so timestamps sort lexicographically across SQLite/Postgres.
func NowISO() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
