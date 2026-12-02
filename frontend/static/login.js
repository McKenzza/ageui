"use strict";

const form = document.querySelector(".login-form");
const message = document.querySelector(".login-error");
const submit = form.querySelector("button");

form.addEventListener("submit", async event => {
  event.preventDefault();
  submit.disabled = true;
  message.textContent = "";

  try {
    const response = await fetch(form.action, {
      method: "POST",
      body: new URLSearchParams(new FormData(form)),
    });
    if (response.ok) {
      location.replace("/");
      return;
    }
    const result = await response.json();
    message.textContent = result.error;
  } catch {
    message.textContent = "Не удалось связаться с сервером. Попробуйте ещё раз.";
  } finally {
    submit.disabled = false;
  }
});
