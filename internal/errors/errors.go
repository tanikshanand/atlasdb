package errors

import "fmt"

type ErrorCode string

const (
	ErrSyntax            ErrorCode = "SYNTAX_ERROR"
	ErrSemantic          ErrorCode = "SEMANTIC_ERROR"
	ErrTableNotFound     ErrorCode = "TABLE_NOT_FOUND"
	ErrDbNotFound        ErrorCode = "DB_NOT_FOUND"
	ErrDuplicateTable    ErrorCode = "DUPLICATE_TABLE"
	ErrDuplicateDb       ErrorCode = "DUPLICATE_DB"
	ErrDuplicateIndex    ErrorCode = "DUPLICATE_INDEX"
	ErrConstraintNotNull ErrorCode = "CONSTRAINT_NOT_NULL"
	ErrConstraintPrimary ErrorCode = "CONSTRAINT_PRIMARY_KEY"
	ErrConstraintUnique  ErrorCode = "CONSTRAINT_UNIQUE"
	ErrTxConflict        ErrorCode = "TX_CONFLICT"
	ErrTxAborted         ErrorCode = "TX_ABORTED"
	ErrInternal          ErrorCode = "INTERNAL_ERROR"
	ErrUnauthorized      ErrorCode = "UNAUTHORIZED"
)

type AtlasError struct {
	Code    ErrorCode
	Message string
	Line    int
	Col     int
	Err     error
}

func (e *AtlasError) Error() string {
	if e.Line > 0 || e.Col > 0 {
		return fmt.Sprintf("[%s] %s (Line: %d, Col: %d)", e.Code, e.Message, e.Line, e.Col)
	}
	if e.Err != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

func (e *AtlasError) Unwrap() error {
	return e.Err
}

func New(code ErrorCode, msg string) *AtlasError {
	return &AtlasError{Code: code, Message: msg}
}

func Wrap(code ErrorCode, err error, msg string) *AtlasError {
	return &AtlasError{Code: code, Message: msg, Err: err}
}

func NewSyntaxError(msg string, line, col int) *AtlasError {
	return &AtlasError{Code: ErrSyntax, Message: msg, Line: line, Col: col}
}
