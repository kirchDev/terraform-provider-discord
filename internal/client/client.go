// Package client is a minimal client for the Discord REST API (v10).
//
// Shape of the API this talks to:
//   - Base URL: https://discord.com/api/v10 ; resources live under /guilds/...,
//     /channels/..., /users/..., /applications/..., /invites/..., /webhooks/...
//   - Auth: Authorization: Bot <token>. A User-Agent is required by Discord.
//   - Bodies are FLAT JSON objects (Discord is not JSON:API). A single resource
//     read returns the object directly; a collection returns a JSON array. The
//     resource id is the string snowflake in the object's "id" field.
//   - Rate limiting is real and enforced per-route: a 429 carries a JSON body
//     {"message":...,"retry_after":<seconds>,"global":<bool>}. The client honours
//     it transparently. Only idempotent methods are retried on transient 5xx.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultEndpoint is the base URL of the Discord REST API.
const DefaultEndpoint = "https://discord.com/api/v10"

// maxAttempts bounds the retry loop for 429 / 5xx responses.
const maxAttempts = 6

// Client talks to the Discord REST API with a bot token.
type Client struct {
	httpClient     *http.Client
	endpoint       string
	token          string
	userAgent      string
	auditLogReason string

	botMu     sync.Mutex
	botUserID string
}

// New constructs a Client. An empty endpoint falls back to DefaultEndpoint. A
// non-empty auditLogReason is sent as X-Audit-Log-Reason on every mutating
// request, so changes show up attributed in the guild's audit log.
func New(endpoint, token, auditLogReason string) *Client {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{
		httpClient: &http.Client{Timeout: 60 * time.Second},
		endpoint:   strings.TrimRight(endpoint, "/"),
		token:      token,
		// Discord rejects requests without a descriptive User-Agent.
		userAgent:      "DiscordBot (https://github.com/kirchDev/terraform-provider-discord, 1.0)",
		auditLogReason: auditLogReason,
	}
}

// WithAuditLogReason returns a client for one operation with its own reason.
// Concurrent resource requests keep using the provider's original default.
func (c *Client) WithAuditLogReason(reason string) *Client {
	return &Client{httpClient: c.httpClient, endpoint: c.endpoint, token: c.token, userAgent: c.userAgent, auditLogReason: reason}
}

// Get fetches a single resource at path and, when out is non-nil, unmarshals the
// flat JSON object into it.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// GetRaw fetches non-JSON data (for example an invite target CSV) with
// the same error handling and rate limits as Get.
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, error) {
	var raw rawResponse
	err := c.do(ctx, http.MethodGet, path, nil, &raw)
	return raw, err
}

type rawResponse []byte

// List fetches a collection at path and returns the raw JSON array elements.
// Each caller unmarshals an element into its own type.
func (c *Client) List(ctx context.Context, path string) ([]json.RawMessage, error) {
	var arr []json.RawMessage
	if err := c.do(ctx, http.MethodGet, path, nil, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

// Write sends body as a FLAT JSON request (POST/PUT/PATCH) and, when out is
// non-nil, unmarshals the flat JSON response object into it. A nil body sends no
// payload (some Discord endpoints — e.g. add-member-role PUT — take none).
func (c *Client) Write(ctx context.Context, method, path string, body, out any) error {
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	return c.do(ctx, method, path, raw, out)
}

// Delete issues a DELETE against path.
func (c *Client) Delete(ctx context.Context, path string) error {
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// BotUserID returns the bot's own user id (GET /users/@me), fetched once and
// cached. Used where the API treats the current user specially (e.g. changing
// the bot's own nickname goes through /members/@me, not /members/{id}).
func (c *Client) BotUserID(ctx context.Context) (string, error) {
	c.botMu.Lock()
	defer c.botMu.Unlock()
	if c.botUserID != "" {
		return c.botUserID, nil
	}
	var u struct {
		ID string `json:"id"`
	}
	if err := c.Get(ctx, "/users/@me", &u); err != nil {
		return "", err
	}
	c.botUserID = u.ID
	return u.ID, nil
}

// WriteMultipart sends a multipart/form-data request: the text fields plus one
// file part (fileField, fileName, fileMime, content). Used for the few endpoints
// Discord requires as multipart rather than JSON (e.g. guild sticker upload).
// Decodes the JSON response into out when set, and shares the same auth,
// audit-log reason and rate-limit handling as the JSON path.
func (c *Client) WriteMultipart(ctx context.Context, method, path string, fields map[string]string, fileField, fileName, fileMime string, content []byte, out any) error {
	return c.writeParts(ctx, method, path, fields, []FilePart{{Field: fileField, Name: fileName, MIME: fileMime, Content: content}}, 0, out)
}

// FilePart contains bytes for a named multipart field. It does not open files
// or follow URLs supplied by a caller.
type FilePart struct {
	Field   string
	Name    string
	MIME    string
	Content []byte
}

// WriteMessageFiles sends the complete message or forum-post request as
// payload_json plus indexed file parts. The request size includes all headers.
func (c *Client) WriteMessageFiles(ctx context.Context, method, path string, body any, files []FilePart, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encoding message payload: %w", err)
	}
	return c.writeParts(ctx, method, path, map[string]string{"payload_json": string(data)}, files, 25<<20, out)
}

func (c *Client) writeParts(ctx context.Context, method, path string, fields map[string]string, files []FilePart, limit int, out any) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return err
		}
	}
	for _, part := range files {
		if strings.ContainsAny(part.MIME+part.Field+part.Name, "\r\n\x00") {
			return fmt.Errorf("invalid multipart file metadata")
		}
		// Discord uses the declared media type to identify guild expression files.
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf("form-data; name=%q; filename=%q", part.Field, part.Name))
		if part.MIME != "" {
			h.Set("Content-Type", part.MIME)
		}
		fw, err := w.CreatePart(h)
		if err != nil {
			return err
		}
		if limit > 0 && len(part.Content) > limit-buf.Len() {
			return fmt.Errorf("message exceeds the 25 MiB request limit")
		}
		if _, err := fw.Write(part.Content); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	if limit > 0 && buf.Len() > limit {
		return fmt.Errorf("message exceeds the 25 MiB request limit")
	}
	return c.doRaw(ctx, method, path, buf.Bytes(), w.FormDataContentType(), out)
}

// NotFound reports whether err is a 404 from the API (useful for Read to drop a
// resource from state when it's gone upstream).
func NotFound(err error) bool {
	var e *APIError
	if errors.As(err, &e) {
		return e.StatusCode == http.StatusNotFound
	}
	return false
}

// APIError is a non-2xx API response. Code is Discord's JSON error code (e.g.
// 10004 "Unknown Guild"), 0 when the body carried none.
type APIError struct {
	StatusCode int
	Code       int
	Method     string
	Path       string
	Body       string
}

func (e *APIError) Error() string {
	status := fmt.Sprintf("discord API %s %s: status %d", e.Method, e.Path, e.StatusCode)
	if e.Code != 0 {
		status += fmt.Sprintf(" (code %d)", e.Code)
	}
	message := status + ": " + e.Body
	switch e.Code {
	case 50083:
		message += ". Unarchive the thread before changing its messages or membership."
	case 160004:
		message += ". This message already has a thread. Import the thread using the source message ID."
	case 160005:
		message += ". The thread is locked. Check MANAGE_THREADS or unlock the thread before retrying."
	}
	if e.StatusCode >= 500 && !idempotent(e.Method) {
		message += ". Discord may have applied the request. Check the remote state before retrying."
	}
	return message
}

// rateLimitBody is the shape Discord returns on a 429.
type rateLimitBody struct {
	RetryAfter float64 `json:"retry_after"`
	Global     bool    `json:"global"`
}

// errorBody carries Discord's structured error code/message on a 4xx/5xx.
type errorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// do issues a request whose body (if any) is JSON.
func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	contentType := ""
	if body != nil {
		contentType = "application/json"
	}
	return c.doRaw(ctx, method, path, body, contentType, out)
}

// doRaw performs an authenticated request with the given Content-Type,
// honours retry_after on 429 and decodes successful JSON or raw responses.
func (c *Client) doRaw(ctx context.Context, method, path string, body []byte, contentType string, out any) error {
	for attempt := 1; ; attempt++ {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, reader)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bot "+c.token)
		req.Header.Set("User-Agent", c.userAgent)
		raw, wantsRaw := out.(*rawResponse)
		if wantsRaw {
			req.Header.Set("Accept", "*/*")
		} else {
			req.Header.Set("Accept", "application/json")
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		// Attribute the change in the guild audit log. Discord ignores the header
		// on GET, so only set it on mutating requests.
		if c.auditLogReason != "" && method != http.MethodGet {
			req.Header.Set("X-Audit-Log-Reason", strings.ReplaceAll(url.QueryEscape(c.auditLogReason), "+", "%20"))
		}

		res, err := c.httpClient.Do(req)
		if err != nil {
			return err
		}
		data, readErr := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if readErr != nil {
			return readErr
		}

		// Rate limited: wait out retry_after (body is most precise; fall back to
		// the Retry-After header) and try again.
		if res.StatusCode == http.StatusTooManyRequests && attempt < maxAttempts {
			if err := sleepCtx(ctx, retryAfter(res, data)); err != nil {
				return err
			}
			continue
		}

		// A 5xx can arrive after Discord committed a change. Replaying a POST
		// could create another invite, channel, message or sticker. PATCH can
		// also create nested objects. A 429 above is an explicit rejection.
		if res.StatusCode >= 500 && idempotent(method) && attempt < maxAttempts {
			if err := sleepCtx(ctx, backoff(attempt)); err != nil {
				return err
			}
			continue
		}

		if res.StatusCode < 200 || res.StatusCode >= 300 {
			apiErr := &APIError{StatusCode: res.StatusCode, Method: method, Path: path, Body: strings.TrimSpace(string(data))}
			var eb errorBody
			if json.Unmarshal(data, &eb) == nil {
				apiErr.Code = eb.Code
			}
			return apiErr
		}

		if wantsRaw {
			*raw = data
		} else if out != nil && len(data) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("decoding %s %s response: %w", method, path, err)
			}
		}
		return nil
	}
}

// Only the idempotent methods used by the provider are safe to replay
// after an ambiguous failure (RFC 9110, section 9.2.2).
func idempotent(method string) bool {
	return method == http.MethodGet || method == http.MethodPut || method == http.MethodDelete
}

// retryAfter derives how long to wait before retrying a 429.
func retryAfter(res *http.Response, data []byte) time.Duration {
	var rl rateLimitBody
	if json.Unmarshal(data, &rl) == nil && rl.RetryAfter > 0 {
		return time.Duration(rl.RetryAfter * float64(time.Second))
	}
	if h := res.Header.Get("Retry-After"); h != "" {
		if secs, err := strconv.ParseFloat(h, 64); err == nil && secs > 0 {
			return time.Duration(secs * float64(time.Second))
		}
	}
	return time.Second
}

// backoff returns the wait before the attempt-th retry of a 5xx (1s, 2s, 4s, …,
// capped at 30s).
func backoff(attempt int) time.Duration {
	d := time.Duration(math.Pow(2, float64(attempt-1))) * time.Second
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// sleepCtx waits for d, returning early if ctx is cancelled.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
