package db

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// idNamespace is the UUIDv5 namespace for IDs derived from content. It must
// never change: derived IDs have to match across instances.
var idNamespace = uuid.MustParse("4e1c0a37-6f0b-4d9e-9b2a-1d6f3c8e7a52")

// newID returns a time-ordered UUIDv7, so a lower ID means an older record.
func newID() string {
	return uuid.Must(uuid.NewV7()).String()
}

func derivedID(kind string, parts ...string) string {
	return uuid.NewSHA1(idNamespace, []byte(kind+"\x00"+strings.Join(parts, "\x00"))).String()
}

func tagID(normalizedTag string) string { return derivedID("tag", normalizedTag) }

func taskTagID(taskID, tagID string) string { return derivedID("task_tag", taskID, tagID) }

func taskDependencyID(taskID, dependsOn string) string {
	return derivedID("task_dependency", taskID, dependsOn)
}

// identityKey identifies a task for duplicate detection: normalized name and
// the set of normalized tags.
func identityKey(normalizedName string, normalizedTags []string) string {
	tags := slices.Clone(normalizedTags)
	slices.Sort(tags)
	tags = slices.Compact(tags)
	sum := sha256.Sum256([]byte(normalizedName + "\x00" + strings.Join(tags, "\x00")))
	return hex.EncodeToString(sum[:])
}

// newInstanceID returns "<hostname>-<uuid>" (doc/sync.md#layout).
func newInstanceID() string {
	host, _ := os.Hostname()
	return sanitizeHostname(host) + "-" + uuid.NewString()
}

func sanitizeHostname(host string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(host) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-.")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-.")
	}
	if s == "" {
		s = "host"
	}
	return s
}
