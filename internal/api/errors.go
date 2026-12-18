package api

import (
	"errors"
	"net/http"
	"strconv"

	"prism/internal/service"
)

func invalidArgumentError(message string) *service.ServiceError {
	return &service.ServiceError{
		Code:    "INVALID_ARGUMENT",
		Message: message,
	}
}

func writeInvalidArgument(w http.ResponseWriter, message string) {
	writeServiceError(w, invalidArgumentError(message))
}

func writePayloadTooLarge(w http.ResponseWriter, limit int64) {
	msg := "request body too large"
	if limit > 0 {
		msg = "request body too large (max " + strconv.FormatInt(limit, 10) + " bytes)"
	}
	WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", msg)
}

func writeDecodeBodyError(w http.ResponseWriter, err error) {
	var tooLarge *requestBodyTooLargeError
	if errors.As(err, &tooLarge) {
		writePayloadTooLarge(w, tooLarge.Limit)
		return
	}
	// Decoder I/O errors can include socket addresses and filesystem-backed
	// reader details. Validation errors are intentionally collapsed at the HTTP
	// boundary; the request shape is all a client needs to correct.
	writeInvalidArgument(w, "invalid request body")
}

// writeServiceError maps service errors to HTTP response codes.
func writeServiceError(w http.ResponseWriter, err error) {
	if err == nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}

	var svcErr *service.ServiceError
	if errors.As(err, &svcErr) {
		var status int
		switch svcErr.Code {
		case "EVIDENCE_READ_FAILED", "EGRESS_READ_FAILED", "UNAVAILABLE":
			status = http.StatusServiceUnavailable
		case "INVALID_ARGUMENT":
			status = http.StatusBadRequest
		case "NOT_FOUND":
			status = http.StatusNotFound
		case "CONFLICT":
			status = http.StatusConflict
		case "FORBIDDEN":
			// A valid credential that may not perform this action: the caller
			// authenticated, so the response says what is actually wrong
			// instead of claiming the credential is bad.
			status = http.StatusForbidden
		case "REGISTRATION_CLOSED":
			// Sign-ups are switched off for this deployment. The request is
			// well formed and nobody was asked to authenticate, so the answer
			// is about policy rather than about a credential.
			status = http.StatusForbidden
		case "RATE_LIMITED":
			// The SSE subscriber cap is the one path that reaches this: the
			// service documents it as 429 and the client should retry rather
			// than treat it as a server fault.
			status = http.StatusTooManyRequests
		default:
			// Internal service errors often wrap database, schema or filesystem
			// details. None of those belong in an HTTP response.
			WriteError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
			return
		}
		WriteError(w, status, svcErr.Code, svcErr.Message)
		return
	}
	WriteError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
}
