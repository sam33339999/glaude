package shell

import "time"

// SetProgressInterval shortens the Bash progress tick for tests and returns
// a function restoring the previous value.
func SetProgressInterval(d time.Duration) func() {
	prev := progressInterval
	progressInterval = d
	return func() { progressInterval = prev }
}

// LastNonEmptyLine exposes lastNonEmptyLine to tests.
var LastNonEmptyLine = lastNonEmptyLine

// NewOutBufForTest exposes the capped buffer: write appends, since reads.
func NewOutBufForTest() (write func(string), since func(int64) (string, int64, bool)) {
	b := &outBuf{}
	return func(s string) { _, _ = b.Write([]byte(s)) }, b.since
}

// MaxBufferBytes exposes the output cap.
const MaxBufferBytes = maxBufferBytes
