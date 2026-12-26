// Copyright 2026 Ahmed Habeeb
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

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
