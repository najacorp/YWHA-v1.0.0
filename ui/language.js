(() => {
  if (window.ywhaLanguage) return;
  window.ywhaLanguage = true;
  const serialize = (doc) => [...doc.querySelectorAll("form:not(#language-form)")].map((form) => ({
    path: form.getAttribute("action") || "",
    controls: [...form.querySelectorAll("input[name], select[name], textarea[name]")],
  }));
  document.addEventListener("submit", async (event) => {
    const form = event.target;
    if (form.id !== "language-form") return;
    event.preventDefault();
    const submit = form.querySelector("button");
    submit.disabled = true;
    try {
      const response = await fetch(form.action, { method: "POST", body: new URLSearchParams(new FormData(form)) });
      if (!response.ok) throw new Error("language");
      const translated = new DOMParser().parseFromString(await response.text(), "text/html");
      if (!translated.querySelector("#language-form")) {
        location.assign(response.url);
        return;
      }
      const originals = serialize(document);
      for (const replacement of serialize(translated)) {
        const prior = originals.find((candidate) => candidate.path === replacement.path);
        if (!prior) continue;
        for (const control of replacement.controls) {
          if (control.type === "hidden" || control.name === "language") continue;
          const old = prior.controls.find((candidate) => candidate.name === control.name);
          if (!old) continue;
          if (old.type === "file") {
            old.setAttribute("aria-label", control.closest("label")?.textContent.trim() || control.name);
            control.replaceWith(old);
          } else if (control.type === "checkbox" || control.type === "radio") {
            control.checked = old.checked;
          } else {
            control.value = old.value;
          }
        }
      }
      document.dispatchEvent(new Event("ywha:replacing"));
      document.documentElement.lang = translated.documentElement.lang;
      document.title = translated.title;
      const scripts = [...translated.body.querySelectorAll("script[src]")].map((script) => script.getAttribute("src"));
      translated.body.querySelectorAll("script").forEach((script) => script.remove());
      document.body.replaceChildren(...translated.body.childNodes);
      window.htmx?.process(document.body);
      for (const path of scripts) {
        if (!["/assets/options.js", "/assets/upload.js", "/assets/deployment.js"].includes(path)) continue;
        const script = document.createElement("script");
        script.src = path;
        document.body.append(script);
      }
      document.getElementById("top-language")?.focus();
    } catch {
      // Fall back to the plain form submission if translation cannot be fetched.
      HTMLFormElement.prototype.submit.call(form);
    } finally {
      submit.disabled = false;
    }
  });
})();
