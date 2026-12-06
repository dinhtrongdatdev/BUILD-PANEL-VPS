package rpc

import "net/http"

// Error is the one error shape that crosses the RPC boundary and reaches the
// browser as {"error":{"code":...,"message":...}}. Message is user-facing
// Vietnamese text; never put internal details in it.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Invalid is a 400 for input that failed validation.
func Invalid(message string) *Error {
	return NewError(http.StatusBadRequest, "invalid", message)
}

var (
	ErrUnauthorized = NewError(http.StatusUnauthorized, "unauthorized", "Chưa đăng nhập hoặc phiên đã hết hạn")
	ErrForbidden    = NewError(http.StatusForbidden, "forbidden", "Không có quyền thực hiện thao tác này")
	ErrElevation    = NewError(http.StatusForbidden, "elevation_required", "Thao tác nhạy cảm, cần nhập lại mã 2FA")
	ErrNotFound     = NewError(http.StatusNotFound, "not_found", "Không tìm thấy")
	ErrRateLimited  = NewError(http.StatusTooManyRequests, "rate_limited", "Quá nhiều yêu cầu, vui lòng thử lại sau")
	ErrInternal     = NewError(http.StatusInternalServerError, "internal", "Lỗi hệ thống, xem log của panel để biết chi tiết")
	ErrUnavailable  = NewError(http.StatusServiceUnavailable, "unavailable", "Dịch vụ lõi của panel chưa sẵn sàng")
)

// ErrorBody is the JSON envelope for errors.
type ErrorBody struct {
	Error *Error `json:"error"`
}
