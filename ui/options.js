(() => {
const choice = document.getElementById("runtime-choice");
const details = document.getElementById("runtime-options");
const applyProfile = () => {
  const current = choice.selectedOptions[0]?.dataset.profile;
  details.hidden = current === "html";
  for (const field of document.querySelectorAll("[data-for]")) {
    const relevant = field.dataset.for.split(" ").includes(current);
    field.hidden = !relevant;
    for (const input of field.querySelectorAll("input,textarea")) input.disabled = !relevant;
  }
};
choice.addEventListener("change", applyProfile);
applyProfile();

})();
