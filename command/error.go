package command

import (
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/hashicorp/go-multierror"

	errorpkg "gitlab.com/scpcorp/xns-s5cmd/error"
	"gitlab.com/scpcorp/xns-s5cmd/log"
	"gitlab.com/scpcorp/xns-s5cmd/storage/url"
)

func printDebug(op string, err error, urls ...*url.URL) {
	command := op
	for _, url := range urls {
		if url != nil {
			command += fmt.Sprintf(" %s", url)
		}
	}

	msg := log.DebugMessage{
		Command:   command,
		Operation: op,
		Err:       cleanupError(err),
	}
	log.Debug(msg)
}

// printError is the helper function to log error messages.
func printError(command, op string, err error) {
	// dont print cancelation errors
	if errorpkg.IsCancelation(err) {
		return
	}

	// Translate well-known XNS/S3 error codes to user-facing messages (AC-8a/8b).
	err = translateXNSError(err)

	// check if we have our own error type
	{
		cerr, ok := err.(*errorpkg.Error)
		if ok {
			cerr.Err = translateXNSError(cerr.Err)
			msg := log.ErrorMessage{
				Err:       cleanupError(cerr.Err),
				Command:   cerr.FullCommand(),
				Operation: cerr.Op,
			}
			log.Error(msg)
			return
		}
	}

	// check if errors are aggregated
	{
		merr, ok := err.(*multierror.Error)
		if ok {
			for _, err := range merr.Errors {
				customErr, ok := err.(*errorpkg.Error)
				if ok {
					msg := log.ErrorMessage{
						Err:       cleanupError(customErr.Err),
						Command:   customErr.FullCommand(),
						Operation: customErr.Op,
					}
					log.Error(msg)
					continue
				}

				msg := log.ErrorMessage{
					Err:       cleanupError(err),
					Command:   command,
					Operation: op,
				}

				log.Error(msg)
			}
			return
		}
	}

	// we don't know the exact error type. log the error as is.
	msg := log.ErrorMessage{
		Err:       cleanupError(err),
		Command:   command,
		Operation: op,
	}
	log.Error(msg)
}

// translateXNSError maps well-known S3 error codes to XNS-branded messages
// (AC-8a, AC-8b). Returns the original error unchanged for all other codes.
//
//   - QuotaExceeded (AC-8a): returns the verbatim <Message> from the S3 XML
//     response, which describes the quota that was hit.
//   - InvalidAccessKeyId / SignatureDoesNotMatch (AC-8b): returns a fixed
//     "Invalid XNS credentials" guidance string.
func translateXNSError(err error) error {
	if err == nil {
		return nil
	}

	var awsErr awserr.Error
	if !errors.As(err, &awsErr) {
		return err
	}

	switch awsErr.Code() {
	case "QuotaExceeded":
		// AC-8a: pass through the gateway's <Message> verbatim.
		msg := awsErr.Message()
		if msg == "" {
			msg = "quota exceeded"
		}
		return fmt.Errorf("%s", msg)

	case "InvalidAccessKeyId", "SignatureDoesNotMatch":
		// AC-8b: replace with actionable XNS guidance.
		return fmt.Errorf("Invalid XNS credentials — run `xns auth login` to reconfigure.")
	}

	return err
}

// cleanupError converts multiline messages into
// a single line.
func cleanupError(err error) string {
	s := strings.Replace(err.Error(), "\n", " ", -1)
	s = strings.Replace(s, "\t", " ", -1)
	s = strings.Replace(s, "  ", " ", -1)
	s = strings.TrimSpace(s)
	return s
}
