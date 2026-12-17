package agy

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

const codeModelDiscovery = "agy_model_discovery_failed"

func modelDiscoveryError() error {
	// CPA also inspects the message. Do not include AGY's unverified "Unknown model ID".
	return &Error{
		Code:              codeModelDiscovery,
		Message:           "Antigravity could not verify the model catalog. Please retry.",
		HTTPStatus:        http.StatusServiceUnavailable,
		Retryable:         true,
		RetryAfterSeconds: 5,
	}
}

func isModelDiscoveryError(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == codeModelDiscovery
}

func catalogFetchFailed(msg string) bool {
	return strings.Contains(msg, "fetchavailablemodels") || strings.Contains(msg, "loadcodeassist") ||
		strings.Contains(msg, "failed to get model config") || strings.Contains(msg, "model unavailable") ||
		strings.Contains(msg, "model not available") || strings.TrimSpace(msg) == "eof"
}

func isACPModelRejection(err *acpRPCError) bool {
	if err == nil {
		return false
	}
	// -32602 means invalid parameters, which can concern fields other than modelId.
	msg := strings.ToLower(err.Message)
	if catalogFetchFailed(msg) {
		return false
	}
	return strings.Contains(msg, "unknown model") || strings.Contains(msg, "model not found") ||
		strings.Contains(msg, "unsupported model") || strings.Contains(msg, "invalid model selection") ||
		strings.Contains(msg, "model not recognized")
}

func (c *acpClient) modelSetupError(err error) error {
	classified := c.wrapErr(err)
	if AsError(classified).Code != "agy_execution_error" {
		return classified
	}
	msg := strings.ToLower(classified.Error())
	var rpcErr *acpRPCError
	if errors.As(err, &rpcErr) {
		// Only interpret a remote refusal as an account error, never a local OS error.
		switch {
		case strings.Contains(msg, "permission_denied"), strings.Contains(msg, "permission denied"):
			return NewError("agy_permission_denied", "Antigravity denied the request", http.StatusForbidden)
		case strings.Contains(msg, "authentication required"):
			return NewError("agy_authentication_error", "Antigravity CLI is not authenticated", http.StatusUnauthorized)
		case isACPModelRejection(rpcErr):
			return modelDiscoveryError()
		}
	}
	if catalogFetchFailed(msg) {
		return modelDiscoveryError()
	}
	return classified
}

func (m acpModelSet) includesModel(model string) bool {
	// Some AGY versions list effort variants without the bare model.
	base := stripEffortSuffix(model)
	for _, options := range [][]acpModelOption{m.Bases, m.Variants} {
		for _, option := range options {
			if stripEffortSuffix(option.ID) == base {
				return true
			}
		}
	}
	return false
}

func setACPModel(ctx context.Context, c *acpClient, info acpSessionInfo, opts agyOptions) error {
	models := info.modelSet()
	// load/resume may omit the catalog. Never infer absence from a saved
	// session, the resident's cache or an empty session/new response.
	fresh := opts.ConversationID == ""
	if fresh && len(models.Bases)+len(models.Variants) == 0 {
		return modelDiscoveryError()
	}
	model := acpModelChoice(opts, models)
	if model == "" {
		return nil
	}
	_, err := c.call(ctx, "session/set_model", map[string]any{"sessionId": info.SessionID, "modelId": model})
	if err == nil {
		return nil
	}
	classified := c.modelSetupError(err)
	var rpcErr *acpRPCError
	if fresh && isModelDiscoveryError(classified) && errors.As(err, &rpcErr) &&
		isACPModelRejection(rpcErr) && !models.includesModel(model) {
		return NewError(errorCodeModelNotFound, "Antigravity model not available: "+model, http.StatusNotFound)
	}
	return classified
}
