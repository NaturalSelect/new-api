package constant

type ContextKey string

const (
	ContextKeyTokenCountMeta  ContextKey = "token_count_meta"
	ContextKeyPromptTokens    ContextKey = "prompt_tokens"
	ContextKeyEstimatedTokens ContextKey = "estimated_tokens"

	ContextKeyOriginalModel    ContextKey = "original_model"
	ContextKeyRequestStartTime ContextKey = "request_start_time"
	ContextKeyEasterEggModel   ContextKey = "easter_egg_model"

	/* token related keys */
	ContextKeyTokenUnlimited         ContextKey = "token_unlimited_quota"
	ContextKeyTokenKey               ContextKey = "token_key"
	ContextKeyTokenId                ContextKey = "token_id"
	ContextKeyPlaygroundToken        ContextKey = "playground_token"
	ContextKeyTokenGroup             ContextKey = "token_group"
	ContextKeyTokenSpecificChannelId ContextKey = "specific_channel_id"
	ContextKeyTokenModelLimitEnabled ContextKey = "token_model_limit_enabled"
	ContextKeyTokenModelLimit        ContextKey = "token_model_limit"
	ContextKeyTokenCrossGroupRetry   ContextKey = "token_cross_group_retry"
	ContextKeyTokenDataMaskingEnabled ContextKey = "token_data_masking_enabled"
	ContextKeyTokenQuotaLimit5h      ContextKey = "token_quota_limit_5h"
	ContextKeyTokenQuotaLimit7d      ContextKey = "token_quota_limit_7d"

	/* channel related keys */
	ContextKeyChannelId                ContextKey = "channel_id"
	ContextKeyChannelName              ContextKey = "channel_name"
	ContextKeyChannelCreateTime        ContextKey = "channel_create_time"
	ContextKeyChannelBaseUrl           ContextKey = "base_url"
	ContextKeyChannelType              ContextKey = "channel_type"
	ContextKeyChannelSetting           ContextKey = "channel_setting"
	ContextKeyChannelOtherSetting      ContextKey = "channel_other_setting"
	ContextKeyChannelParamOverride     ContextKey = "param_override"
	ContextKeyChannelHeaderOverride    ContextKey = "header_override"
	ContextKeyChannelOrganization      ContextKey = "channel_organization"
	ContextKeyChannelAutoBan           ContextKey = "auto_ban"
	ContextKeyChannelModelMapping      ContextKey = "model_mapping"
	ContextKeyChannelStatusCodeMapping ContextKey = "status_code_mapping"
	ContextKeyChannelIsMultiKey        ContextKey = "channel_is_multi_key"
	ContextKeyChannelMultiKeyIndex     ContextKey = "channel_multi_key_index"
	ContextKeyChannelKey               ContextKey = "channel_key"

	ContextKeyAutoGroup           ContextKey = "auto_group"
	ContextKeyAutoGroupIndex      ContextKey = "auto_group_index"
	ContextKeyAutoGroupRetryIndex ContextKey = "auto_group_retry_index"

	/* user related keys */
	ContextKeyUserId      ContextKey = "id"
	ContextKeyUserSetting ContextKey = "user_setting"
	ContextKeyUserQuota   ContextKey = "user_quota"
	ContextKeyUserStatus  ContextKey = "user_status"
	ContextKeyUserEmail   ContextKey = "user_email"
	ContextKeyUserGroup   ContextKey = "user_group"
	ContextKeyUsingGroup  ContextKey = "group"
	ContextKeyUserName    ContextKey = "username"

	ContextKeyLocalCountTokens ContextKey = "local_count_tokens"

	// ContextKeyStreamKeepAliveBytes stores the *atomic.Int64 counting keep-alive bytes written to the client.
	ContextKeyStreamKeepAliveBytes ContextKey = "stream_keepalive_bytes"
	// ContextKeyRelayFailed marks a relay request that ended in error, even if the committed HTTP status is 200.
	ContextKeyRelayFailed ContextKey = "relay_failed"

	ContextKeySystemPromptOverride ContextKey = "system_prompt_override"

	// ContextKeyFileSourcesToCleanup stores file sources that need cleanup when request ends
	ContextKeyFileSourcesToCleanup ContextKey = "file_sources_to_cleanup"

	// ContextKeyAdminRejectReason stores an admin-only reject/block reason extracted from upstream responses.
	// It is not returned to end users, but can be persisted into consume/error logs for debugging.
	ContextKeyAdminRejectReason ContextKey = "admin_reject_reason"

	// ContextKeyLanguage stores the user's language preference for i18n
	ContextKeyLanguage ContextKey = "language"
	ContextKeyIsStream ContextKey = "is_stream"

	// ContextKeyWarningLogRecorded marks that a content-policy warning has already been
	// recorded for this HTTP request, preventing duplicate WarningLog rows when the same
	// client request retries across multiple channels.
	ContextKeyWarningLogRecorded ContextKey = "warning_log_recorded"

	// ContextKeyTrafficCapture stores the *trafficcapture.Session collecting this request's traffic.
	// It is absent whenever capture is disabled, so readers must treat a missing key as "off".
	ContextKeyTrafficCapture       ContextKey = "traffic_capture"
	ContextKeyTrafficCaptureWriter ContextKey = "traffic_capture_writer"

	// ContextKeyRequestContentEncoding stores the Content-Encoding the client compressed its request body with.
	// It is set only after the body was successfully wrapped by a decoder, so it is always a supported algorithm.
	ContextKeyRequestContentEncoding ContextKey = "request_content_encoding"

	// ContextKeyTypeSafeUpstreamError holds the raw TypeSafe error body ({"detail": ...}) of the
	// latest failed attempt so the relay error renderer can return it to the client verbatim.
	ContextKeyTypeSafeUpstreamError ContextKey = "typesafe_upstream_error"

	// ContextKeyClaudeSignatureModel stores the resolved Claude model name used to bind encrypted thinking signatures.
	ContextKeyClaudeSignatureModel ContextKey = "claude_signature_model"

	// ContextKeyMessageThreadTurn stores the *service.MessageThreadTurn of a /v1/messages request that carries a thread.
	// It is absent for every other request, so readers must treat a missing key as "no thread".
	ContextKeyMessageThreadTurn ContextKey = "message_thread_turn"

	// ContextKeyResponsesConversationTurn stores the *service.ResponsesConversationTurn of a /v1/responses request whose conversation the gateway caches.
	// It is absent for every other request, so readers must treat a missing key as "not cached".
	ContextKeyResponsesConversationTurn ContextKey = "responses_conversation_turn"
)
