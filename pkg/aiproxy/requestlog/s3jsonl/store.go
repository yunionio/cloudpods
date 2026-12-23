// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package s3jsonl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"yunion.io/x/log"
	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
)

const (
	fileHourLayout   = "20060102-15"
	fileMinuteLayout = "20060102-1504"
)

const maxStoreQueryLimit = 20000

var errObjectNotFound = errors.New("object not found")

// Options configures the S3 JSONL request log store.
type Options struct {
	Enabled               bool
	LocalDir              string
	UploadEnabled         bool
	UploadIntervalSeconds int
	SegmentMinutes        int
	S3Endpoint            string
	S3AccessKey           string
	S3SecretKey           string
	S3Bucket              string
	S3Secure              bool
	S3Prefix              string
	Instance              string
}

type objectStore interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Put(ctx context.Context, key string, body []byte) error
}

// s3ListGetter is the subset of S3 read operations used by Query. It is an
// interface so query logic can be tested without a real S3 endpoint.
type s3ListGetter interface {
	ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// Store persists request logs as hourly JSONL objects in S3, preserving the
// original chat-YYYYMMDD-HH-<instance>.jsonl object naming and overwrite-append
// behavior. It also implements basic time-range/predicate queries over those
// objects.
type Store struct {
	opts Options
	now  func() time.Time

	store    objectStore
	client   s3ListGetter
	clientMu sync.Mutex

	mu        sync.Mutex
	cacheKey  string
	cacheBody []byte
	cacheOK   bool

	keyCacheMu   sync.Mutex
	keyCacheBody []string
	keyCacheAt   time.Time
}

const keyCacheTTL = 15 * time.Second
const queryReadWorkers = 8

func New(opts Options) *Store {
	if opts.SegmentMinutes <= 0 || opts.SegmentMinutes > 60 {
		opts.SegmentMinutes = 60
	}
	if opts.Instance == "" {
		opts.Instance, _ = os.Hostname()
	}
	return &Store{opts: opts, now: time.Now}
}

func segmentStart(ts time.Time, minutes int) time.Time {
	if minutes <= 0 || minutes > 60 {
		minutes = 60
	}
	return ts.Truncate(time.Duration(minutes) * time.Minute)
}

func logFileName(ts time.Time, minutes int) string {
	start := segmentStart(ts, minutes)
	if minutes >= 60 {
		return "chat-" + start.Format(fileHourLayout) + ".jsonl"
	}
	return "chat-" + start.Format(fileMinuteLayout) + ".jsonl"
}

func (s *Store) objectKey(ts time.Time) string {
	start := segmentStart(ts, s.opts.SegmentMinutes)
	return UploadKey(s.opts.S3Prefix, start, logFileName(ts, s.opts.SegmentMinutes), s.opts.Instance)
}

// UploadKey returns the original S3 object key layout.
func UploadKey(prefix string, ts time.Time, filename string, instance string) string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	base := strings.TrimSuffix(filepath.Base(filename), ".jsonl")
	if instance != "" {
		base += "-" + strings.NewReplacer("/", "_", "\\", "_").Replace(instance)
	}
	key := "date=" + ts.Format("2006-01-02") + "/hour=" + ts.Format("15") + "/" + base + ".jsonl"
	if prefix == "" {
		return key
	}
	return prefix + "/" + key
}

func (s *Store) getObjectStoreLocked() (objectStore, error) {
	if s.store != nil {
		return s.store, nil
	}
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if s.store != nil {
		return s.store, nil
	}
	client, err := s.s3Client()
	if err != nil {
		return nil, err
	}
	s.store = &s3ObjectStore{
		client: client,
		bucket: s.opts.S3Bucket,
	}
	return s.store, nil
}

// WriteBatch appends records to hourly JSONL objects. Records are grouped by
// object key; each affected object is read once, extended, and PUT back.
func (s *Store) WriteBatch(ctx context.Context, records []requestlog.Record) error {
	if s == nil || len(records) == 0 {
		return nil
	}
	now := s.now()
	grouped := make(map[string][]requestlog.Record)
	keys := make([]string, 0, 1)
	for i := range records {
		rec := records[i]
		if rec.Timestamp.IsZero() {
			rec.Timestamp = now
		}
		rec.Normalize()
		key := s.objectKey(rec.Timestamp)
		if _, ok := grouped[key]; !ok {
			keys = append(keys, key)
		}
		grouped[key] = append(grouped[key], rec)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := s.putBatch(ctx, key, grouped[key]); err != nil {
			return err
		}
	}
	s.invalidateKeyCache()
	return nil
}

func (s *Store) invalidateKeyCache() {
	s.keyCacheMu.Lock()
	s.keyCacheAt = time.Time{}
	s.keyCacheBody = nil
	s.keyCacheMu.Unlock()
}

func (s *Store) putBatch(ctx context.Context, key string, records []requestlog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	objStore, err := s.getObjectStoreLocked()
	if err != nil {
		return err
	}

	var base []byte
	if s.cacheOK && s.cacheKey == key {
		base = append([]byte(nil), s.cacheBody...)
	} else {
		body, err := objStore.Get(ctx, key)
		if err != nil {
			if !isObjectNotFound(err) {
				return err
			}
		} else {
			base = body
		}
	}

	body := make([]byte, len(base), len(base)+256*len(records))
	copy(body, base)
	for i := range records {
		data, err := json.Marshal(&records[i])
		if err != nil {
			log.Errorf("marshal aiproxy request log: %v", err)
			continue
		}
		body = append(body, data...)
		body = append(body, '\n')
	}
	if err := objStore.Put(ctx, key, body); err != nil {
		return err
	}
	s.cacheKey = key
	s.cacheBody = body
	s.cacheOK = true
	return nil
}

// Query scans S3 objects in the requested time range and applies the
// backend-agnostic filter. It bounds the number of matched records scanned to
// avoid unbounded memory usage.
func (s *Store) Query(ctx context.Context, q requestlog.Query) (*requestlog.QueryResult, error) {
	ret := &requestlog.QueryResult{Records: []requestlog.Record{}}
	if s == nil || !s.opts.Enabled {
		return ret, nil
	}
	if q.End.IsZero() {
		q.End = s.now()
	}
	if q.Start.IsZero() {
		q.Start = q.End.Add(-time.Hour)
	}
	if q.End.Before(q.Start) {
		return nil, errors.New("end must be after start")
	}
	if q.Limit <= 0 {
		q.Limit = 1000
	}
	if q.Limit > maxStoreQueryLimit {
		q.Limit = maxStoreQueryLimit
	}
	instance := q.Instance
	if !q.AllInstances && instance == "" {
		instance = s.opts.Instance
	}
	client := s.client
	if client == nil {
		s3client, err := s.s3Client()
		if err != nil {
			return nil, err
		}
		client = s3client
	}
	scanCap := q.MaxScanRecords
	if scanCap <= 0 {
		scanCap = 10000
		if q.Offset+q.Limit > scanCap {
			scanCap = q.Offset + q.Limit
		}
	}

	prefixes := hourPrefixes(s.opts.S3Prefix, q.Start, q.End)
	prefixSet := make(map[string]struct{}, len(prefixes))
	for _, prefix := range prefixes {
		prefixSet[prefix] = struct{}{}
	}
	allKeys, err := s.listAllKeys(ctx, client)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0)
	for _, key := range allKeys {
		if !objectMatchesInstance(key, instance) {
			continue
		}
		slash := strings.LastIndex(key, "/")
		if slash < 0 {
			continue
		}
		if _, ok := prefixSet[key[:slash+1]]; !ok {
			continue
		}
		keys = append(keys, key)
	}
	if q.OrderDesc {
		for i, j := 0, len(keys)-1; i < j; i, j = i+1, j-1 {
			keys[i], keys[j] = keys[j], keys[i]
		}
	}

	matches := make([]requestlog.Record, 0)
	scanObjects := 0
	truncated := false
	for startIdx := 0; startIdx < len(keys) && !truncated; startIdx += queryReadWorkers {
		if q.MaxScanObjects > 0 && scanObjects >= q.MaxScanObjects {
			truncated = true
			break
		}
		endIdx := startIdx + queryReadWorkers
		if endIdx > len(keys) {
			endIdx = len(keys)
		}
		if q.MaxScanObjects > 0 && endIdx > startIdx+q.MaxScanObjects-scanObjects {
			endIdx = startIdx + q.MaxScanObjects - scanObjects
		}
		batch := keys[startIdx:endIdx]
		scanObjects += len(batch)
		remaining := scanCap - len(matches)
		if remaining <= 0 {
			truncated = true
			break
		}
		batchRecords := make([][]requestlog.Record, len(batch))
		batchHit := make([]bool, len(batch))
		batchErrs := make([]error, len(batch))
		var wg sync.WaitGroup
		wg.Add(len(batch))
		for i := range batch {
			i := i
			go func() {
				defer wg.Done()
				recs, hit, err := s.readObjectRecords(ctx, client, batch[i], &q, remaining)
				batchRecords[i] = recs
				batchHit[i] = hit
				batchErrs[i] = err
			}()
		}
		wg.Wait()
		for i := range batch {
			if batchErrs[i] != nil {
				return nil, batchErrs[i]
			}
			for _, rec := range batchRecords[i] {
				if len(matches) >= scanCap {
					truncated = true
					break
				}
				matches = append(matches, rec)
			}
			if truncated {
				break
			}
			if batchHit[i] && len(matches) >= scanCap {
				truncated = true
				break
			}
		}
	}

	if q.OrderDesc {
		sort.SliceStable(matches, func(i, j int) bool {
			if !matches[i].Timestamp.Equal(matches[j].Timestamp) {
				return matches[i].Timestamp.After(matches[j].Timestamp)
			}
			return matches[i].RequestID > matches[j].RequestID
		})
	}
	ret.Total = len(matches)
	ret.Truncated = truncated

	start := q.Offset
	if start > len(matches) {
		start = len(matches)
	}
	end := start + q.Limit
	if end > len(matches) {
		end = len(matches)
	}
	if q.Limit <= 0 {
		end = len(matches)
	}
	page := matches[start:end]
	if !q.IncludePayload {
		for i := range page {
			page[i] = requestlog.StripPayload(page[i])
		}
	}
	ret.Records = page
	return ret, nil
}

func (s *Store) readObjectRecords(
	ctx context.Context,
	client s3ListGetter,
	key string,
	q *requestlog.Query,
	limit int,
) ([]requestlog.Record, bool, error) {
	out, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.opts.S3Bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		if isObjectNotFound(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer out.Body.Close()
	scanner := bufio.NewScanner(out.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	records := make([]requestlog.Record, 0)
	for scanner.Scan() {
		var rec requestlog.Record
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			continue
		}
		if !requestlog.Match(&rec, q) {
			continue
		}
		if len(records) >= limit {
			return records, true, nil
		}
		records = append(records, rec)
	}
	if err := scanner.Err(); err != nil {
		return nil, false, err
	}
	return records, false, nil
}

func (s *Store) listAllKeys(ctx context.Context, client s3ListGetter) ([]string, error) {
	s.keyCacheMu.Lock()
	defer s.keyCacheMu.Unlock()
	now := s.now()
	if !s.keyCacheAt.IsZero() && now.Sub(s.keyCacheAt) < keyCacheTTL {
		return append([]string(nil), s.keyCacheBody...), nil
	}
	in := &s3.ListObjectsV2Input{
		Bucket: aws.String(s.opts.S3Bucket),
		Prefix: aws.String(strings.Trim(strings.TrimSpace(s.opts.S3Prefix), "/")),
	}
	keys := make([]string, 0)
	for {
		out, err := client.ListObjectsV2(ctx, in)
		if err != nil {
			return nil, err
		}
		for _, obj := range out.Contents {
			keys = append(keys, aws.ToString(obj.Key))
		}
		if !aws.ToBool(out.IsTruncated) || out.NextContinuationToken == nil {
			break
		}
		in.ContinuationToken = out.NextContinuationToken
	}
	sort.Strings(keys)
	s.keyCacheBody = keys
	s.keyCacheAt = now
	return append([]string(nil), keys...), nil
}

func (s *Store) collectPrefix(
	ctx context.Context,
	client s3ListGetter,
	prefix string,
	instance string,
	q *requestlog.Query,
	scanCap int,
	scanObjects *int,
	matches *[]requestlog.Record,
) (bool, error) {
	in := &s3.ListObjectsV2Input{
		Bucket: aws.String(s.opts.S3Bucket),
		Prefix: aws.String(prefix),
	}
	keys := make([]string, 0)
	for {
		out, err := client.ListObjectsV2(ctx, in)
		if err != nil {
			return false, err
		}
		for _, obj := range out.Contents {
			key := aws.ToString(obj.Key)
			if objectMatchesInstance(key, instance) {
				keys = append(keys, key)
			}
		}
		if !aws.ToBool(out.IsTruncated) || out.NextContinuationToken == nil {
			break
		}
		in.ContinuationToken = out.NextContinuationToken
	}
	if q.OrderDesc {
		sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	} else {
		sort.Strings(keys)
	}
	for _, key := range keys {
		if q.MaxScanObjects > 0 && *scanObjects >= q.MaxScanObjects {
			return true, nil
		}
		*scanObjects++
		stopped, err := s.collectObject(ctx, client, key, q, scanCap, matches)
		if err != nil {
			return false, err
		}
		if stopped {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) collectObject(
	ctx context.Context,
	client s3ListGetter,
	key string,
	q *requestlog.Query,
	scanCap int,
	matches *[]requestlog.Record,
) (bool, error) {
	out, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.opts.S3Bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		if isObjectNotFound(err) {
			return false, nil
		}
		return false, err
	}
	defer out.Body.Close()
	scanner := bufio.NewScanner(out.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		var rec requestlog.Record
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			continue
		}
		if !requestlog.Match(&rec, q) {
			continue
		}
		if len(*matches) >= scanCap {
			return true, nil
		}
		*matches = append(*matches, rec)
	}
	if err := scanner.Err(); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Store) Flush(ctx context.Context) error { return nil }
func (s *Store) Close(ctx context.Context) error { return nil }

func (s *Store) Capabilities() requestlog.Capabilities {
	return requestlog.Capabilities{
		RequiresTimeRange:  true,
		SupportsPushdown:   false,
		SupportsExactTotal: false,
		SupportsCursor:     false,
		MaxLimit:           maxStoreQueryLimit,
	}
}

func (s *Store) s3Client() (*s3.Client, error) {
	if s.opts.S3Endpoint == "" || s.opts.S3Bucket == "" || s.opts.S3AccessKey == "" || s.opts.S3SecretKey == "" {
		return nil, errors.New("missing S3 config")
	}
	endpoint := strings.TrimSpace(s.opts.S3Endpoint)
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		if s.opts.S3Secure {
			endpoint = "https://" + endpoint
		} else {
			endpoint = "http://" + endpoint
		}
	}
	return s3.NewFromConfig(aws.Config{
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider(s.opts.S3AccessKey, s.opts.S3SecretKey, ""),
		BaseEndpoint: aws.String(endpoint),
	}, func(o *s3.Options) {
		o.UsePathStyle = true
	}), nil
}

type s3ObjectStore struct {
	client      *s3.Client
	bucket      string
	ensureOnce  sync.Once
	ensureError error
}

func (s *s3ObjectStore) Get(ctx context.Context, key string) ([]byte, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		if isObjectNotFound(err) {
			return nil, errObjectNotFound
		}
		return nil, err
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

func (s *s3ObjectStore) Put(ctx context.Context, key string, body []byte) error {
	s.ensureOnce.Do(func() {
		s.ensureError = ensureBucket(ctx, s.client, s.bucket)
	})
	if s.ensureError != nil {
		return s.ensureError
	}
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   bytes.NewReader(body),
	})
	return err
}

func isObjectNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errObjectNotFound) {
		return true
	}
	var nsk *types.NoSuchKey
	if errors.As(err, &nsk) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound", "NoSuchBucket":
			return true
		}
	}
	return false
}

func hourObjectPrefix(prefix string, ts time.Time) string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	key := "date=" + ts.Format("2006-01-02") + "/hour=" + ts.Format("15") + "/"
	if prefix == "" {
		return key
	}
	return prefix + "/" + key
}

func hourPrefixes(prefix string, start, end time.Time) []string {
	start = start.Truncate(time.Hour)
	end = end.Truncate(time.Hour)
	ret := make([]string, 0)
	for ts := start; !ts.After(end); ts = ts.Add(time.Hour) {
		ret = append(ret, hourObjectPrefix(prefix, ts))
	}
	return ret
}

func instanceSuffix(instance string) string {
	if instance == "" {
		return ""
	}
	return "-" + strings.NewReplacer("/", "_", "\\", "_").Replace(instance) + ".jsonl"
}

func objectMatchesInstance(key string, instance string) bool {
	base := filepath.Base(key)
	if !strings.HasPrefix(base, "chat-") || !strings.HasSuffix(base, ".jsonl") {
		return false
	}
	suffix := instanceSuffix(instance)
	return suffix == "" || strings.HasSuffix(base, suffix)
}

func ensureBucket(ctx context.Context, client *s3.Client, bucket string) error {
	_, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	if err == nil {
		return nil
	}
	_, err = client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	return err
}
