const password = document.querySelector('[name="password"]');
const toggle = document.querySelector('.login-field button');

function showPassword(visible) {
  password.type = visible ? "text" : "password";
  toggle.setAttribute("aria-pressed", visible);
}

toggle.hidden = false;
toggle.addEventListener("click", () => showPassword(password.type === "password"));
password.form.addEventListener("submit", () => showPassword(false));
window.addEventListener("pagehide", () => showPassword(false));
