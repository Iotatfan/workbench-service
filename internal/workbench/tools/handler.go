package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/common"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
)

const MaxBodyBytes = 8 * 1024

func BodyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if c.Request.ContentLength > MaxBodyBytes {
			common.APIErrorResponse(c, 413, "payload_too_large", "Request body exceeds 8 KiB.", "")
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxBodyBytes)
		c.Next()
	}
}

type Handler struct{ service *Service }

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) List(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	items, err := h.service.List(ctx)
	if err != nil {
		respondError(c, err)
		return
	}
	if items == nil {
		items = []Item{}
	}
	common.WriteJSON(c, http.StatusOK, gin.H{"tools": items})
}

func (h *Handler) Create(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	principal, ok := contributors.FromContext(c.Request.Context())
	if !ok {
		respondError(c, contributors.ErrUnauthenticated)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			common.APIErrorResponse(c, 413, "payload_too_large", "Request body exceeds 8 KiB.", "")
			return
		}
		respondError(c, ErrInvalidInput)
		return
	}
	in, err := decodeInput(body)
	if err != nil {
		respondError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := h.service.Create(ctx, principal, in)
	if err != nil {
		respondError(c, err)
		return
	}
	common.WriteJSON(c, http.StatusCreated, gin.H{"tool": result})
}

func decodeInput(body []byte) (Input, error) {
	if !utf8.Valid(body) {
		return Input{}, ErrInvalidInput
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return Input{}, ErrInvalidInput
	}
	fields := make(map[string]string, 4)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return Input{}, ErrInvalidInput
		}
		key, ok := token.(string)
		if !ok {
			return Input{}, ErrInvalidInput
		}
		if _, exists := fields[key]; exists {
			return Input{}, ErrInvalidInput
		}
		switch key {
		case "name", "description", "url", "category":
		default:
			return Input{}, ErrInvalidInput
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil || string(value) == "null" {
			return Input{}, ErrInvalidInput
		}
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			return Input{}, ErrInvalidInput
		}
		fields[key] = text
	}
	if _, err := dec.Token(); err != nil {
		return Input{}, ErrInvalidInput
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Input{}, ErrInvalidInput
	}
	return Input{Name: fields["name"], Description: fields["description"], URL: fields["url"], Category: fields["category"]}, nil
}

func respondError(c *gin.Context, err error) {
	var duplicate *DuplicateError
	switch {
	case errors.Is(err, contributors.ErrUnauthenticated):
		common.APIErrorResponse(c, 401, "authentication_required", "Sign in to submit a tool.", "")
	case errors.Is(err, contributors.ErrNotApproved):
		common.APIErrorResponse(c, 403, "contributor_not_whitelisted", "This contributor is not approved.", "")
	case errors.Is(err, ErrInvalidInput):
		common.APIErrorResponse(c, 400, "invalid_input", "Provide valid tool metadata and an HTTPS URL.", "")
	case errors.Is(err, ErrSourceNotWhitelisted):
		common.APIErrorResponse(c, 403, "source_not_whitelisted", "Submit a URL on your GitHub Pages hostname or an external hostname approved for your account.", "")
	case errors.As(err, &duplicate):
		common.APIErrorResponse(c, 409, "tool_already_exists", "This tool already exists.", duplicate.ToolID)
	default:
		common.APIErrorResponse(c, 503, "service_unavailable", "The catalog is temporarily unavailable.", "")
	}
}
