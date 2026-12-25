for (const field of document.querySelectorAll(".login-field")) {
  const password = field.querySelector("input");
  const toggle = field.querySelector("button");

  function showPassword(visible) {
    password.type = visible ? "text" : "password";
    toggle.setAttribute("aria-pressed", visible);
  }

  toggle.hidden = false;
  toggle.setAttribute("aria-controls", password.id);
  toggle.addEventListener("click", () => showPassword(password.type === "password"));
  password.form.addEventListener("submit", () => showPassword(false));
  window.addEventListener("pagehide", () => showPassword(false));
}

const changePassword = document.querySelector(".password-page form");
if (changePassword) {
  const submit = changePassword.querySelector('[type="submit"]');
  changePassword.addEventListener("submit", () => {
    submit.disabled = true;
    submit.textContent = "正在修改…";
  });
  window.addEventListener("pageshow", () => {
    submit.disabled = false;
    submit.textContent = "修改并重新登录";
  });
}
