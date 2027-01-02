package feed

import (
	"io"
	"os"
	"time"

	"github.com/mwyvr/firehose"
)

// statLocal looks up a local feed. Opening a pipe could wait forever.
func statLocal(path string) (os.FileInfo, error) {
	fi, err := os.Stat(path)
	if err == nil && !fi.Mode().IsRegular() {
		return nil, firehose.Errorf(firehose.EINVALID, "not a regular file")
	}
	return fi, err
}

// fetchLocal reads a local feed.
func (f *Fetcher) fetchLocal(fd *firehose.Feed) (res result) {
	res.feed = fd
	fail := func(err error) result {
		res.upd, res.err = f.failure(fd, err), err
		return res
	}

	path := firehose.LocalFeedPath(fd.URL)
	fi, err := statLocal(path)
	if err != nil {
		return fail(err)
	}

	now := f.Now()
	mtime := fi.ModTime().UTC().Format(time.RFC3339Nano)
	if fd.LastModified != "" && fd.LastModified == mtime && fd.SettingsKey == f.settingsKey(fd) {
		res.upd = unchanged(fd, now) // unchanged, like a 304
		return res
	}

	fh, err := os.Open(path)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = fh.Close() }()

	parsed, err := parseDocument(io.LimitReader(fh, maxBodyBytes), fd.Fields)
	if err != nil {
		return fail(parseError(err, fi.Size(), ""))
	}

	strip, err := compileStrip(fd.StripSelectors)
	if err != nil {
		return fail(firehose.Errorf(firehose.EINVALID, "strip_selectors: %v", err))
	}

	f.accept(&res, parsed, fd.URL, now, strip)
	res.upd.LastModified = &mtime
	return res
}
