package feed

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

// describe names what went wrong: a status code and a reason in plain words.
// Both appear on the health page, which may be public, so neither carries
// credentials or this machine's addresses. The log has the full error.
func describe(err error) (code, reason string) {
	var (
		own      *firehose.Error
		ne       net.Error
		dns      *net.DNSError
		invalid  x509.CertificateInvalidError
		wrong    x509.HostnameError
		unknown  x509.UnknownAuthorityError
		notTLS   tls.RecordHeaderError
		internal = firehose.EINTERNAL
		network  = firehose.ENETWORK
	)
	switch {
	case errors.As(err, &own):
		return own.Code, own.Message
	case errors.As(err, &ne) && ne.Timeout(), errors.Is(err, context.DeadlineExceeded):
		return firehose.ETIMEOUT, "no answer in time"
	case errors.As(err, &dns) && dns.IsNotFound:
		return network, "host name not found"
	case errors.As(err, &dns):
		return network, "host name lookup failed"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return network, "the site's certificate is expired or not yet valid"
	case errors.As(err, &wrong):
		return network, "the site's certificate is for another host"
	case errors.As(err, &unknown), errors.As(err, &invalid):
		return network, "the site's certificate is not trusted"
	case errors.As(err, &notTLS), errors.Is(err, http.ErrSchemeMismatch):
		return network, "the site does not answer in HTTPS"
	case errors.Is(err, syscall.ECONNREFUSED):
		return network, "connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return network, "connection reset"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return network, "host unreachable"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return network, "connection closed early"
	case errors.Is(err, os.ErrNotExist):
		return firehose.ENOTFOUND, "no such file"
	case errors.Is(err, os.ErrPermission):
		return internal, "no permission to read the file"
	}
	// These errors quote an address before the cause.
	var ue *url.Error
	var oe *net.OpError
	switch {
	case errors.As(err, &oe):
		return network, oe.Err.Error()
	case errors.As(err, &ue):
		return network, ue.Err.Error()
	}
	return internal, "unexpected error, see the log"
}

// challenged reports whether Cloudflare answered with its bot check.
func challenged(resp *http.Response) bool { return resp.Header.Get("Cf-Mitigated") == "challenge" }

// blockedByCloudflare reports whether Cloudflare, or a site behind it, refused
// the request.
func blockedByCloudflare(resp *http.Response) bool {
	return challenged(resp) || resp.StatusCode == http.StatusForbidden &&
		strings.EqualFold(resp.Header.Get("Server"), "cloudflare")
}

// httpError explains a response that is neither 2xx nor 304.
func httpError(resp *http.Response) *firehose.Error {
	msg := strings.TrimSpace("HTTP " + strconv.Itoa(resp.StatusCode) + " " + http.StatusText(resp.StatusCode))
	code := firehose.EHTTP
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		code = firehose.ENOTFOUND
	case challenged(resp):
		msg += ": stopped by Cloudflare's bot check"
	case resp.StatusCode == http.StatusUnauthorized:
		msg += ": needs a login"
	case blockedByCloudflare(resp):
		msg += ": blocked, the site is behind Cloudflare"
	case resp.StatusCode == http.StatusTooManyRequests:
		msg += ": a longer fetch_every may help"
	case resp.StatusCode == http.StatusForbidden:
		msg += ": blocked, another user_agent may help"
	case resp.StatusCode >= 500:
		msg += ": trouble at the site"
	}
	if wait := retryAfter(resp, time.Now()); wait > 0 {
		msg += "; asked to wait " + firehose.Span(wait)
	}
	return firehose.Errorf(code, "%s", msg)
}

// downloadError explains a body that broke off.
func downloadError(err error) *firehose.Error {
	code, reason := describe(err)
	if code == firehose.ETIMEOUT {
		reason = "stalled"
	}
	return firehose.Errorf(code, "download cut short: %s", reason)
}

// parseError explains a document of size bytes that is not a readable feed.
func parseError(err error, size int64, contentType string) *firehose.Error {
	var own *firehose.Error
	switch {
	case errors.As(err, &own):
		return own
	case size == 0:
		return firehose.Errorf(firehose.EPARSE, "empty response")
	case size >= maxBodyBytes:
		return firehose.Errorf(firehose.EPARSE, "larger than %d MiB: %v", maxBodyBytes>>20, err)
	case !errors.Is(err, gofeed.ErrFeedTypeNotDetected):
		return firehose.Errorf(firehose.EPARSE, "broken feed: %v", err)
	}
	if mt, _, e := mime.ParseMediaType(contentType); e == nil {
		return firehose.Errorf(firehose.EPARSE, "not a feed, the site sent %s", mt)
	}
	return firehose.Errorf(firehose.EPARSE, "not a feed")
}
