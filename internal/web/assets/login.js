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

"use strict";

// The sign-in form. It lives in its own file, not inside the page, so the
// server can send a Content-Security-Policy that allows no inline script.

const form = document.getElementById("login-form");
const status = document.getElementById("login-status");
const button = document.getElementById("login-button");

document.getElementById("login-user").focus();

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  status.textContent = "";
  status.className = "status";
  button.disabled = true;
  try {
    const response = await fetch("/api/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        username: document.getElementById("login-user").value.trim(),
        password: document.getElementById("login-pass").value
      })
    });
    let data = null;
    try {
      data = await response.json();
    } catch (error) {
      data = null;
    }
    if (!response.ok) {
      status.textContent = (data && data.error) || "Cannot sign in.";
      status.className = "status bad";
      button.disabled = false;
      document.getElementById("login-pass").value = "";
      document.getElementById("login-pass").focus();
      return;
    }
    window.location.href = "/";
  } catch (error) {
    status.textContent = "Cannot reach the server: " + error.message;
    status.className = "status bad";
    button.disabled = false;
  }
});
