package firehose

import "strings"

// A local feed has a URL of the form file:///path.
const localFeedScheme = "file://"

// IsLocalFeed reports whether url names a local file.
func IsLocalFeed(url string) bool { return strings.HasPrefix(url, localFeedScheme) }

// LocalFeedPath returns the path of a local feed.
func LocalFeedPath(url string) string { return strings.TrimPrefix(url, localFeedScheme) }
