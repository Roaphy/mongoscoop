package web

import "encoding/json"

// jsonUnmarshal is a tiny helper so the test file reads without an import in
// every function that decodes an answer.
func jsonUnmarshal(data []byte, into any) error {
	return json.Unmarshal(data, into)
}
