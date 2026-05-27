package command

import (
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws/awserr"
)

// TestTranslateXNSErrorQuotaExceeded verifies AC-8a: QuotaExceeded S3 errors
// return the verbatim <Message> from the S3 XML response.
func TestTranslateXNSErrorQuotaExceeded(t *testing.T) {
	msg := "Storage quota of 500 GiB exceeded for account alice@example.com"
	err := awserr.New("QuotaExceeded", msg, nil)

	translated := translateXNSError(err)
	if translated == nil {
		t.Fatal("expected non-nil error")
	}
	if translated.Error() != msg {
		t.Errorf("AC-8a: expected verbatim message %q, got %q", msg, translated.Error())
	}
}

// TestTranslateXNSErrorQuotaExceededEmptyMessage verifies AC-8a fallback when
// the S3 XML <Message> is empty.
func TestTranslateXNSErrorQuotaExceededEmptyMessage(t *testing.T) {
	err := awserr.New("QuotaExceeded", "", nil)
	translated := translateXNSError(err)
	if translated == nil || translated.Error() == "" {
		t.Error("expected non-empty fallback message for QuotaExceeded with no message")
	}
}

// TestTranslateXNSErrorInvalidAccessKeyId verifies AC-8b: InvalidAccessKeyId
// returns the XNS credential guidance string.
func TestTranslateXNSErrorInvalidAccessKeyId(t *testing.T) {
	err := awserr.New("InvalidAccessKeyId", "The access key ID does not exist", nil)
	translated := translateXNSError(err)
	if translated == nil {
		t.Fatal("expected non-nil error")
	}
	want := "Invalid XNS credentials"
	if !strings.Contains(translated.Error(), want) {
		t.Errorf("AC-8b: expected %q in translated error, got %q", want, translated.Error())
	}
	if !strings.Contains(translated.Error(), "xns auth login") {
		t.Errorf("AC-8b: expected 'xns auth login' guidance in translated error, got %q", translated.Error())
	}
}

// TestTranslateXNSErrorSignatureDoesNotMatch verifies AC-8b: SignatureDoesNotMatch
// returns the XNS credential guidance string.
func TestTranslateXNSErrorSignatureDoesNotMatch(t *testing.T) {
	err := awserr.New("SignatureDoesNotMatch", "The request signature we calculated does not match", nil)
	translated := translateXNSError(err)
	if translated == nil {
		t.Fatal("expected non-nil error")
	}
	want := "Invalid XNS credentials"
	if !strings.Contains(translated.Error(), want) {
		t.Errorf("AC-8b: expected %q in translated error, got %q", want, translated.Error())
	}
}

// TestTranslateXNSErrorPassthrough verifies that unrecognised error codes are
// returned unchanged.
func TestTranslateXNSErrorPassthrough(t *testing.T) {
	original := awserr.New("NoSuchBucket", "The specified bucket does not exist", nil)
	translated := translateXNSError(original)
	if translated != original {
		t.Errorf("expected passthrough for NoSuchBucket, got %v", translated)
	}
}

// TestTranslateXNSErrorNil verifies nil input returns nil.
func TestTranslateXNSErrorNil(t *testing.T) {
	if translateXNSError(nil) != nil {
		t.Error("expected nil for nil input")
	}
}

// TestTranslateXNSErrorNonAWS verifies that non-AWS errors pass through unchanged.
func TestTranslateXNSErrorNonAWS(t *testing.T) {
	err := &testPlainError{msg: "some plain error"}
	translated := translateXNSError(err)
	if translated != err {
		t.Errorf("expected non-AWS error to pass through unchanged, got %v", translated)
	}
}

type testPlainError struct{ msg string }

func (e *testPlainError) Error() string { return e.msg }
