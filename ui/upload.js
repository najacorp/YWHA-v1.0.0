(() => {
const form = document.getElementById("archive-form");
const progress = document.getElementById("upload-progress");
form.addEventListener("submit", (event) => {
  if (!form.reportValidity()) return;
  event.preventDefault();
  const req = new XMLHttpRequest();
  const submit = form.querySelector("button");
  progress.hidden = false;
  submit.disabled = true;
  req.open("POST", form.action);
  req.upload.addEventListener("progress", (p) => {
    if (p.lengthComputable) progress.value = 100 * p.loaded / p.total;
  });
  req.onload = () => {
    if (req.status === 200 && new URL(req.responseURL).pathname.startsWith("/publish/")) {
      location.assign(req.responseURL);
      return;
    }
    // Reloading the form would discard the server diagnostics.
    const parsed = new DOMParser().parseFromString(req.responseText, "text/html");
    const error = parsed.querySelector('[role="alert"]');
    const existing = document.getElementById("upload-error");
    if (existing) existing.remove();
    const alert = document.createElement("div");
    alert.id = "upload-error";
    alert.className = "error";
    alert.role = "alert";
    alert.textContent = error?.textContent.trim() || (document.documentElement.lang === "en" ? "The upload failed." : "O envio falhou.");
    form.prepend(alert);
    submit.disabled = false;
    progress.hidden = true;
  };
  req.onerror = () => req.onload();
  req.send(new FormData(form));
});

})();
