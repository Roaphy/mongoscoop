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
