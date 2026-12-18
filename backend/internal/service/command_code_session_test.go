package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const commandCodeTestChatURL = "https://api.commandcode.ai/provider/v1/chat/completions"

// Production shape: a deepseek-platform API-key account pointed at Command Code.
func commandCodeSessionTestAccount() *Account {
	return &Account{
		ID:       10,
		Platform: PlatformDeepseek,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"base_url":                   "https://api.commandcode.ai/provider",
			credKeyHeaderOverrideEnabled: true,
			credKeyHeaderOverrides:       map[string]any{"user-agent": "curl/8.5.0"},
		},
	}
}

func requireSingleCommandCodeSessionHeader(t *testing.T, headers http.Header) string {
	t.Helper()
	var got []string
	for key, values := range headers {
		if strings.EqualFold(key, commandCodeSessionHeader) {
			got = append(got, values...)
		}
	}
	require.Len(t, got, 1)
	require.True(t, isCommandCodeSessionIDValid(got[0]), "invalid session id %q", got[0])
	return got[0]
}

func TestCommandCodeSessionHeaderAlwaysPresentForCommandCodeHost(t *testing.T) {
	headers := make(http.Header)
	applyOpenCodeSessionHeader(newOpenCodeSessionTestContext(t, ""), commandCodeSessionTestAccount(), commandCodeTestChatURL, headers)
	requireSingleCommandCodeSessionHeader(t, headers)
	require.Empty(t, headers.Get(openCodeSessionHeader), "must not leak OpenCode header to Command Code")
}

func TestCommandCodeSessionHeaderForAllEndpointsAndPlatformAccount(t *testing.T) {
	for _, target := range []string{
		"https://api.commandcode.ai/provider/v1/chat/completions",
		"https://api.commandcode.ai/provider/v1/responses",
		"https://api.commandcode.ai/provider/v1/messages",
	} {
		headers := make(http.Header)
		applyOpenCodeSessionHeader(newOpenCodeSessionTestContext(t, ""), commandCodeSessionTestAccount(), target, headers)
		requireSingleCommandCodeSessionHeader(t, headers)
	}
	// command_code platform account behind a relay still gets the header.
	platformAccount := &Account{Platform: PlatformCommandCode, Type: AccountTypeAPIKey}
	headers := make(http.Header)
	applyOpenCodeSessionHeader(newOpenCodeSessionTestContext(t, ""), platformAccount, "https://relay.example.com/v1/chat/completions", headers)
	requireSingleCommandCodeSessionHeader(t, headers)
}

func TestCommandCodeSessionHeaderNotSentToOtherHosts(t *testing.T) {
	for _, target := range []string{
		"https://api.deepseek.com/chat/completions",
		"https://api.commandcode.ai.evil.example/v1/chat/completions",
		"http://api.commandcode.ai/provider/v1/chat/completions",
	} {
		c := newOpenCodeSessionTestContext(t, "")
		c.Request.Header.Set(commandCodeSessionHeader, "secret-conversation")
		account := &Account{Platform: PlatformDeepseek, Type: AccountTypeAPIKey}
		headers := make(http.Header)
		applyOpenCodeSessionHeader(c, account, target, headers)
		require.Empty(t, headers.Get(commandCodeSessionHeader), target)
	}
}

func TestCommandCodeSessionHeaderPrefersCallerValue(t *testing.T) {
	c := newOpenCodeSessionTestContext(t, "")
	c.Request.Header.Set(commandCodeSessionHeader, " conv-abc ")
	c.Request.Header.Set("session_id", "other")
	headers := make(http.Header)
	headers.Set("commandcode-session-id", "stale-lowercase")
	applyOpenCodeSessionHeader(c, commandCodeSessionTestAccount(), commandCodeTestChatURL, headers)
	require.Equal(t, "conv-abc", requireSingleCommandCodeSessionHeader(t, headers))
}

func TestCommandCodeSessionHeaderUsesExplicitClientSession(t *testing.T) {
	c := newOpenCodeSessionTestContext(t, "")
	c.Request.Header.Set("session_id", "hermes-session-1")
	headers := make(http.Header)
	applyOpenCodeSessionHeader(c, commandCodeSessionTestAccount(), commandCodeTestChatURL, headers)
	require.Equal(t, "hermes-session-1", requireSingleCommandCodeSessionHeader(t, headers))

	body := []byte(`{"model":"deepseek/deepseek-v4-flash","prompt_cache_key":"pck-42","messages":[{"role":"user","content":"hi"}]}`)
	headers = make(http.Header)
	applyOpenCodeSessionHeader(newOpenCodeSessionTestContext(t, ""), commandCodeSessionTestAccount(), commandCodeTestChatURL, headers, body)
	require.Equal(t, "pck-42", requireSingleCommandCodeSessionHeader(t, headers))
}

func TestCommandCodeSessionHeaderStableAcrossTurnsWithoutClientSession(t *testing.T) {
	turn1 := []byte(`{"model":"deepseek/deepseek-v4-flash","messages":[{"role":"system","content":"You are July."},{"role":"user","content":"summarise the inbox"}]}`)
	turn2 := []byte(`{"model":"deepseek/deepseek-v4-flash","messages":[{"role":"system","content":"You are July."},{"role":"user","content":"summarise the inbox"},{"role":"assistant","content":"done"},{"role":"user","content":"now the calendar"}]}`)
	other := []byte(`{"model":"deepseek/deepseek-v4-flash","messages":[{"role":"system","content":"You are July."},{"role":"user","content":"a different conversation"}]}`)

	apply := func(body []byte) string {
		headers := make(http.Header)
		applyOpenCodeSessionHeader(newOpenCodeSessionTestContext(t, ""), commandCodeSessionTestAccount(), commandCodeTestChatURL, headers, body)
		return requireSingleCommandCodeSessionHeader(t, headers)
	}
	first := apply(turn1)
	require.Equal(t, first, apply(turn2), "same conversation must reuse its session id")
	require.NotEqual(t, first, apply(other), "different conversations must not share a session id")
	require.NotContains(t, first, "inbox", "prompt content must not be forwarded")
	_, err := uuid.Parse(first)
	require.NoError(t, err)
}

func TestCommandCodeSessionHeaderNormalizesInvalidValues(t *testing.T) {
	for _, raw := range []string{strings.Repeat("a", 257), "has space", "中文会话"} {
		c := newOpenCodeSessionTestContext(t, "")
		c.Request.Header.Set(commandCodeSessionHeader, raw)
		headers := make(http.Header)
		applyOpenCodeSessionHeader(c, commandCodeSessionTestAccount(), commandCodeTestChatURL, headers)
		got := requireSingleCommandCodeSessionHeader(t, headers)

		headers2 := make(http.Header)
		c2 := newOpenCodeSessionTestContext(t, "")
		c2.Request.Header.Set(commandCodeSessionHeader, raw)
		applyOpenCodeSessionHeader(c2, commandCodeSessionTestAccount(), commandCodeTestChatURL, headers2)
		require.Equal(t, got, headers2.Get(commandCodeSessionHeader), "normalization must be deterministic")
	}
	require.True(t, isCommandCodeSessionIDValid(strings.Repeat("a", 256)))
}
