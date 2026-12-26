// Copyright 2026 Ahmed Habeeb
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

package web

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Roaphy/mongoscoop/internal/errhelp"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

const maxRetryAttempts = 3

var (
	retryHTTP5xx      = regexp.MustCompile(`(?i)(http|status|code)[^0-9]{0,8}5[0-9][0-9]\b`)
	retryMongoCode    = regexp.MustCompile(`(?i)(code|code:)[^0-9]{0,4}(6|7|89|91|112|189|262|9001|10107|11600|11602|13435|13436)\b`)
	retryAfterPattern = regexp.MustCompile(`(?i)retry[- ]after\s*[:=]?\s*([0-9]+)`)
)

// isRetryableRunError classifies a mongosh failure. Only transient network
// problems, rate limits (429), server errors (5xx) and MongoDB retryable error
// codes qualify. Authentication, TLS, read-only and time-limit failures do not.
func isRetryableRunError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mongosh.ErrCancelled) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	raw := strings.TrimSpace(err.Error())
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "did not finish before the time limit") {
		return false
	}
	if strings.Contains(lower, "too many requests") || strings.Contains(lower, "rate limit") || strings.Contains(lower, "status 429") || strings.Contains(lower, "http 429") || strings.Contains(lower, "code 429") {
		return true
	}
	if retryHTTP5xx.MatchString(raw) {
		return true
	}
	if strings.Contains(lower, "retryablewriteerror") || strings.Contains(lower, "transienttransactionerror") || strings.Contains(lower, "unknowntransactioncommitresult") {
		return true
	}
	if retryMongoCode.MatchString(raw) {
		return true
	}
	help := errhelp.Explain(raw)
	if help.Kind == errhelp.KindNetwork {
		return true
	}
	for _, pattern := range []string{
		"econnreset", "connection reset", "connection closed", "socket closed", "broken pipe",
		"hostunreachable", "host unreachable", "networkinterfaceexceededtimelimit",
		"shutdowninprogress", "primarysteppeddown", "not primary", "interrupted due to replstatechange",
		"write conflict", "server selection", "connection timed out", "i/o timeout",
	} {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

// retryAfterDuration reads a Retry-After value from the error text, in seconds.
func retryAfterDuration(raw string) time.Duration {
	match := retryAfterPattern.FindStringSubmatch(raw)
	if len(match) != 2 {
		return 0
	}
	seconds, err := strconv.Atoi(match[1])
	if err != nil || seconds <= 0 {
		return 0
	}
	if seconds > 30 {
		seconds = 30
	}
	return time.Duration(seconds) * time.Second
}

// retryDelay is exponential backoff with jitter, or the server's Retry-After
// value when the error carries one.
func (s *Server) retryDelay(attempt int, err error) time.Duration {
	if after := retryAfterDuration(err.Error()); after > 0 {
		return after
	}
	base := s.retryBase
	if base <= 0 {
		base = 250 * time.Millisecond
	}
	delay := base << attempt
	if delay > 10*time.Second {
		delay = 10 * time.Second
	}
	// Add up to 25% jitter so many jobs do not retry at the same instant.
	if delay > 0 {
		jitter := time.Duration(rand.Int63n(int64(delay/4) + 1))
		delay += jitter
	}
	if delay > 15*time.Second {
		delay = 15 * time.Second
	}
	return delay
}

func (s *Server) waitRetry(ctx context.Context, delay time.Duration) error {
	if s.retrySleep != nil {
		return s.retrySleep(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// runWithRetry runs one export attempt and retries transient failures up to
// maxRetryAttempts. Each retry is added to the run log and counted in
// app_retry_attempts_total.
func (s *Server) runWithRetry(ctx context.Context, p runParams, jb *job) (*mongosh.Output, int, error) {
	runner := mongosh.Runner{Bin: p.bin, ReadOnly: p.conn.ReadOnly}
	maxRetries := 0
	if p.retry {
		maxRetries = maxRetryAttempts
	}
	retries := 0
	retryLog := []string{}
	var out *mongosh.Output
	var runErr error
	for {
		out, runErr = runner.RunText(ctx, p.uri, p.code, p.textOption)
		if runErr == nil {
			break
		}
		if retries >= maxRetries || !isRetryableRunError(runErr) || ctx.Err() != nil {
			break
		}
		delay := s.retryDelay(retries, runErr)
		retries++
		s.RecordRetryAttempt()
		line := fmt.Sprintf("retry %d/%d in %s: %s", retries, maxRetries, delay.Round(time.Millisecond), mongosh.Redact(runErr.Error()))
		retryLog = append(retryLog, line)
		if jb != nil {
			s.jobs.setRetryCount(jb, retries)
			s.jobs.setPhase(jb, "retrying", 0)
		}
		if sleepErr := s.waitRetry(ctx, delay); sleepErr != nil {
			if out == nil {
				out = &mongosh.Output{}
			}
			out.Log = append(append([]string{}, retryLog...), out.Log...)
			if errors.Is(sleepErr, context.Canceled) {
				return out, retries, mongosh.ErrCancelled
			}
			return out, retries, fmt.Errorf("mongosh did not finish before the time limit: %w", sleepErr)
		}
	}
	if out == nil {
		out = &mongosh.Output{}
	}
	if len(retryLog) > 0 {
		out.Log = append(append([]string{}, retryLog...), out.Log...)
	}
	if jb != nil && retries > 0 {
		s.jobs.setRetryCount(jb, retries)
	}
	return out, retries, runErr
}
