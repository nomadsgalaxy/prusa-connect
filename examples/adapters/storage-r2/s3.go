package r2

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// partSize is one part of a multipart upload. R2 takes parts from 5 MiB,
	// all of one size but the last, and at most 10,000: 80 GB in one file.
	partSize = 8 << 20
	// attempts is how often one request is tried before its error counts.
	attempts = 3
	// slowest is the slowest connection an upload is given time for, in bytes
	// a second.
	slowest = 50 << 10
	// idleWindow is how long a download may bring nothing before it is over.
	idleWindow = 20 * time.Second
)

// errGone reports an object the bucket does not hold.
var errGone = errors.New("r2: the bucket holds no such object")

// bucket is the S3 calls this store needs, signed with AWS Signature V4.
type bucket struct {
	base, keyID, secret string // base is https://host/bucket
	http                *http.Client
}

func newBucket(endpoint, name, keyID, secret string) *bucket {
	return &bucket{
		base: strings.TrimRight(endpoint, "/") + "/" + name, keyID: keyID, secret: secret,
		http: &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
			TLSHandshakeTimeout:   3 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		}},
	}
}

func hmac256(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))

	return mac.Sum(nil)
}

// sign adds the headers of AWS Signature V4. payload is the hex SHA-256 of the
// body, so the bucket refuses a body that changed on the way.
func (b *bucket) sign(req *http.Request, payload string, now time.Time) {
	stamp := now.UTC().Format("20060102T150405Z")
	scope := stamp[:8] + "/auto/s3/aws4_request"

	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", payload)

	names, lines := "host;x-amz-content-sha256;x-amz-date", "host:"+req.URL.Host+
		"\nx-amz-content-sha256:"+payload+"\nx-amz-date:"+stamp+"\n"
	if part := req.Header.Get("Range"); part != "" {
		names = "host;range;x-amz-content-sha256;x-amz-date"
		lines = strings.Replace(lines, "\nx-amz-content", "\nrange:"+part+"\nx-amz-content", 1)
	}

	canonical := strings.Join([]string{
		req.Method, req.URL.EscapedPath(), req.URL.RawQuery, lines, names, payload,
	}, "\n")
	digest := sha256.Sum256([]byte(canonical))

	key := []byte("AWS4" + b.secret)
	for _, step := range []string{stamp[:8], "auto", "s3", "aws4_request"} {
		key = hmac256(key, step)
	}

	signature := hmac256(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(digest[:]))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+b.keyID+"/"+scope+
		", SignedHeaders="+names+", Signature="+hex.EncodeToString(signature))
}

// send makes one request, again after a failure that can pass. The caller
// closes the body of the answer. ctx bounds the body too.
func (b *bucket) send(
	ctx context.Context, method, key string, query url.Values, span string, body io.ReadSeeker,
) (*http.Response, error) {
	digest, size := sha256.New(), int64(0)

	if body != nil {
		var err error
		if size, err = io.Copy(digest, body); err != nil {
			return nil, err
		}
	}

	target := b.base
	if key != "" {
		target += "/" + key
	}

	if query != nil {
		target += "?" + query.Encode()
	}

	var failed error

	for try := range attempts {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, errors.Join(failed, ctx.Err())
			case <-time.After(time.Duration(try) * time.Second):
			}
		}

		var payload io.Reader = http.NoBody

		if size > 0 {
			if _, err := body.Seek(0, io.SeekStart); err != nil {
				return nil, err
			}

			payload = io.NopCloser(body)
		}

		req, err := http.NewRequestWithContext(ctx, method, target, payload)
		if err != nil {
			return nil, err
		}

		req.ContentLength = size

		if span != "" {
			req.Header.Set("Range", span)
		}

		b.sign(req, hex.EncodeToString(digest.Sum(nil)), time.Now())

		answer, err := b.http.Do(req)
		if err != nil {
			// The URL holds the account's name. The cause under it does not.
			var asked *url.Error
			if errors.As(err, &asked) {
				err = asked.Err
			}

			failed = fmt.Errorf("r2: %s: %w", method, err)

			continue
		}

		if answer.StatusCode < http.StatusMultipleChoices {
			return answer, nil
		}

		said, _ := io.ReadAll(io.LimitReader(answer.Body, 4<<10))
		_ = answer.Body.Close()

		if answer.StatusCode == http.StatusNotFound {
			return nil, errGone
		}

		failed = fmt.Errorf("r2: %s was answered %s %s", method, answer.Status, codeOf(said))
		if answer.StatusCode < 500 && answer.StatusCode != http.StatusTooManyRequests {
			return nil, failed
		}
	}

	return nil, failed
}

// codeOf is the error code in an S3 answer, such as AccessDenied.
func codeOf(body []byte) string {
	var said struct {
		Code string `xml:"Code"`
	}

	_ = xml.Unmarshal(body, &said)

	return said.Code
}

// ask is send for a small answer, read into out when out is not nil.
func (b *bucket) ask(
	ctx context.Context, method, key string, query url.Values, body []byte, out any,
) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute+time.Duration(len(body)/slowest)*time.Second)
	defer cancel()

	answer, err := b.send(ctx, method, key, query, "", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	defer func() { _ = answer.Body.Close() }()

	if out != nil {
		if err = xml.NewDecoder(answer.Body).Decode(out); err != nil {
			return nil, fmt.Errorf("r2: read the answer: %w", err)
		}
	}

	return answer.Header, nil
}

// get opens an object from offset, for length bytes or to the end for -1.
func (b *bucket) get(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	span := "bytes=" + strconv.FormatInt(offset, 10) + "-"
	if length >= 0 {
		span += strconv.FormatInt(offset+length-1, 10)
	}

	// The reader outlives the supervised call it is opened in, so ctx ends the
	// opening and not the reading.
	reading, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, cancel)

	answer, err := b.send(reading, http.MethodGet, key, nil, span, nil)

	if !stop() && err == nil {
		_ = answer.Body.Close()
		err = ctx.Err()
	}

	if err == nil && answer.StatusCode != http.StatusPartialContent {
		_ = answer.Body.Close()
		err = fmt.Errorf("r2: asked for a range, answered %s", answer.Status)
	}

	if err != nil {
		cancel()

		return nil, err
	}

	return &idleBody{ReadCloser: answer.Body, cancel: cancel}, nil
}

// idleBody ends a download that stopped bringing bytes. The time a slow reader
// takes between two reads does not count.
type idleBody struct {
	io.ReadCloser

	cancel context.CancelFunc
}

func (b *idleBody) Read(p []byte) (int, error) {
	timer := time.AfterFunc(idleWindow, b.cancel)
	defer timer.Stop()

	return b.ReadCloser.Read(p)
}

func (b *idleBody) Close() error {
	defer b.cancel()

	return b.ReadCloser.Close()
}

// size is the length of an object, and errGone when there is none.
func (b *bucket) size(ctx context.Context, key string) (int64, error) {
	head, err := b.ask(ctx, http.MethodHead, key, nil, nil, nil)
	if err != nil {
		return 0, err
	}

	return strconv.ParseInt(head.Get("Content-Length"), 10, 64)
}

func (b *bucket) remove(ctx context.Context, key string) error {
	_, err := b.ask(ctx, http.MethodDelete, key, nil, nil, nil)

	return err
}

// object is one entry of a bucket listing.
type object struct {
	Key          string    `xml:"Key"`
	LastModified time.Time `xml:"LastModified"`
}

// list is every object under prefix.
func (b *bucket) list(ctx context.Context, prefix string) ([]object, error) {
	var all []object

	query := url.Values{"list-type": {"2"}, "prefix": {prefix}}

	for {
		var page struct {
			Contents []object `xml:"Contents"`
			Next     string   `xml:"NextContinuationToken"`
		}

		if _, err := b.ask(ctx, http.MethodGet, "", query, nil, &page); err != nil {
			return nil, err
		}

		all = append(all, page.Contents...)

		if page.Next == "" {
			return all, nil
		}

		query.Set("continuation-token", page.Next)
	}
}

// upload is one multipart upload.
type upload struct {
	bucket *bucket
	key    string
	id     string
	tags   []string
}

func (b *bucket) begin(ctx context.Context, key string) (*upload, error) {
	var made struct {
		ID string `xml:"UploadId"`
	}

	if _, err := b.ask(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, nil, &made); err != nil {
		return nil, err
	}

	return &upload{bucket: b, key: key, id: made.ID}, nil
}

func (u *upload) part(ctx context.Context, data []byte) error {
	head, err := u.bucket.ask(ctx, http.MethodPut, u.key, url.Values{
		"partNumber": {strconv.Itoa(len(u.tags) + 1)}, "uploadId": {u.id},
	}, data, nil)
	if err != nil {
		return err
	}

	u.tags = append(u.tags, head.Get("ETag"))

	return nil
}

func (u *upload) finish(ctx context.Context) error {
	type part struct {
		PartNumber int
		ETag       string
	}

	list := struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Part    []part
	}{}
	for i, tag := range u.tags {
		list.Part = append(list.Part, part{PartNumber: i + 1, ETag: tag})
	}

	body, err := xml.Marshal(list)
	if err != nil {
		return err
	}

	// S3 can answer 200 and put an error in the body.
	var said struct {
		XMLName xml.Name
		Code    string `xml:"Code"`
	}

	if _, err = u.bucket.ask(ctx, http.MethodPost, u.key, url.Values{"uploadId": {u.id}}, body, &said); err != nil {
		return err
	}

	if said.XMLName.Local == "Error" {
		return fmt.Errorf("r2: the upload was not put together: %s", said.Code)
	}

	return nil
}

func (u *upload) abort(ctx context.Context) error {
	_, err := u.bucket.ask(ctx, http.MethodDelete, u.key, url.Values{"uploadId": {u.id}}, nil, nil)

	return err
}

// put uploads size bytes of r, in parts when there is more than one.
func (b *bucket) put(ctx context.Context, key string, r io.Reader, size int64) error {
	buffer := make([]byte, min(size, partSize))

	if size <= partSize {
		if _, err := io.ReadFull(r, buffer); err != nil {
			return err
		}

		_, err := b.ask(ctx, http.MethodPut, key, nil, buffer, nil)

		return err
	}

	up, err := b.begin(ctx, key)
	if err != nil {
		return err
	}

	for left := size; left > 0 && err == nil; left -= int64(len(buffer)) {
		buffer = buffer[:min(left, partSize)]
		if _, err = io.ReadFull(r, buffer); err == nil {
			err = up.part(ctx, buffer)
		}
	}

	if err == nil {
		err = up.finish(ctx)
	}

	if err != nil {
		// R2 drops an unfinished upload by itself after 7 days.
		_ = up.abort(context.WithoutCancel(ctx))
	}

	return err
}
