(() => {
const stream = document.getElementById("job-stream");
stream?.addEventListener("htmx:sseBeforeMessage", (event) => {
  event.preventDefault();
  const job = JSON.parse(event.detail.data);
  const state = document.getElementById("job-state");
  if (state.textContent !== job.state) state.textContent = job.state;
  document.getElementById("job-active").textContent = job.active || "—";
  const list = document.getElementById("job-events");
  const steps = (job.events || []).map((name) => {
    const item = document.createElement("li");
    item.textContent = name;
    return item;
  });
  list.replaceChildren(...steps);
  const diagnostic = document.getElementById("job-diagnostic");
  diagnostic.textContent = job.diagnostic;
  diagnostic.hidden = !job.diagnostic;
  document.getElementById("job-cancel").hidden = job.done;
  document.getElementById("job-retry").hidden = !job.retry;
});

})();
