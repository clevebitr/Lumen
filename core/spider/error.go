package spider

import (
	"errors"
	"fmt"
)

// 错误码，与契约文档一致。
const (
	CodeRule        = "rule"
	CodeNetwork     = "network"
	CodeChallenge   = "challenge"
	CodeTimeout     = "timeout"
	CodeUnsupported = "unsupported"
	CodeRuntime     = "runtime"
	CodeSite        = "site"
)

// Error 为跨边界传递的统一错误。
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// Error 返回带错误码的文本。
func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewError 构造不可重试的错误。
func NewError(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// NewErrorf 构造带格式化的不可重试错误。
func NewErrorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Wrap 将普通错误包装为指定错误码，已是 *Error 时保持原样。
func Wrap(code string, err error) error {
	if err == nil {
		return nil
	}

	var typed *Error
	if errors.As(err, &typed) {
		return err
	}

	return &Error{Code: code, Message: err.Error(), Retryable: true}
}

// CodeOf 提取错误的错误码，非契约错误时返回空串。
func CodeOf(err error) string {
	var typed *Error
	if errors.As(err, &typed) {
		return typed.Code
	}

	return ""
}
