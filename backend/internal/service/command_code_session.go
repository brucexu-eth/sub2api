package service

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// commandCodeSessionHeader 是 Command Code Provider API 自 2026-12-23 00:00 UTC 起
// 对 GOAT / Pro / Max 套餐强制要求的会话头：Chat Completions、Responses、Messages
// 三个接口缺失时返回 400 session_id_required。取值为不超过 256 个可见 ASCII 字符，
// 同一对话复用同一值（影响上游缓存计费）。
const (
	commandCodeSessionHeader    = "CommandCode-Session-Id"
	commandCodeSessionMaxLength = 256
	commandCodeSessionNamespace = "sub2api-commandcode-session:"
)

func shouldSendCommandCodeSessionHeader(account *Account, targetURL string) bool {
	return account.IsCommandCode() || isOfficialCommandCodeHost(targetURL)
}

// applyCommandCodeSessionHeader sets CommandCode-Session-Id on requests bound for
// Command Code. Priority: caller's CommandCode-Session-Id, an account header
// override, explicit client session headers / body fields (shared with the
// OpenCode resolver), a hash of the conversation's stable content anchor (first
// user message, system prompt, tools), and finally a random UUID so the request
// is never rejected for a missing session.
func applyCommandCodeSessionHeader(c *gin.Context, account *Account, targetURL string, headers http.Header, bodies ...[]byte) {
	if headers == nil || !shouldSendCommandCodeSessionHeader(account, targetURL) {
		return
	}
	payloads := append(openCodeInboundBodies(c), bodies...)
	sessionID := resolveCommandCodeSessionID(c, headers, payloads...)
	for key := range headers {
		if strings.EqualFold(key, commandCodeSessionHeader) {
			delete(headers, key)
		}
	}
	headers.Set(commandCodeSessionHeader, sessionID)
}

func resolveCommandCodeSessionID(c *gin.Context, headers http.Header, bodies ...[]byte) string {
	if c != nil && c.Request != nil {
		if sessionID := commandCodeSessionCandidate(c.GetHeader(commandCodeSessionHeader)); sessionID != "" {
			return normalizeCommandCodeSessionID(sessionID)
		}
	}
	for key, values := range headers {
		if strings.EqualFold(key, commandCodeSessionHeader) && len(values) > 0 {
			if sessionID := commandCodeSessionCandidate(values[0]); sessionID != "" {
				return normalizeCommandCodeSessionID(sessionID)
			}
		}
	}
	if sessionID := resolveOpenCodeSessionID(c, nil, false, bodies...); sessionID != "" {
		return normalizeCommandCodeSessionID(sessionID)
	}
	for _, body := range bodies {
		if seed := deriveOpenAIAnchoredContentSessionSeed(body); seed != "" {
			// Never forward prompt content upstream: always hash the content seed.
			return uuid.NewSHA1(uuid.NameSpaceURL, []byte(commandCodeSessionNamespace+seed)).String()
		}
	}
	return uuid.NewString()
}

// commandCodeSessionCandidate trims a caller/override value and rejects control
// characters; over-long or non-ASCII values are kept so normalization can map
// them to a stable UUID instead of falling back to a random one.
func commandCodeSessionCandidate(raw string) string {
	if !utf8.ValidString(raw) {
		return ""
	}
	trimmed := strings.TrimSpace(raw)
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	return trimmed
}

// normalizeCommandCodeSessionID keeps values Command Code accepts verbatim
// (1-256 visible ASCII characters) and maps anything else to a stable UUID.
func normalizeCommandCodeSessionID(raw string) string {
	if isCommandCodeSessionIDValid(raw) {
		return raw
	}
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(commandCodeSessionNamespace+raw)).String()
}

func isCommandCodeSessionIDValid(value string) bool {
	if value == "" || len(value) > commandCodeSessionMaxLength {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x21 || value[i] > 0x7e {
			return false
		}
	}
	return true
}
