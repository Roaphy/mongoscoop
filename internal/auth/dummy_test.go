package auth

import "testing"

// A sign-in for a name that does not exist runs one dummy check, so the answer
// time does not say which names exist on the server.
func TestDummyVerifyAlwaysSaysNo(t *testing.T) {
	if dummyHash == "" {
		t.Fatal("the dummy hash was not made at startup")
	}
	if !Verify(dummyHash, "mongoscoop dummy password, never typed") {
		t.Fatal("the dummy hash does not verify against the word it was made from")
	}
	for _, password := range []string{"", "anything at all", "mongoscoop dummy password, never typed!"} {
		if DummyVerify(password) {
			t.Errorf("DummyVerify(%q) said yes", password)
		}
	}
}
