const search = document.querySelector("#api-search");
const groups = document.querySelectorAll(".api-group");
const empty = document.querySelector("#api-empty");

function filterEndpoints() {
  const terms = search.value.toLowerCase().trim().split(/\s+/);
  let matches = 0;
  for (const group of groups) {
    const heading = group.querySelector("h2").textContent;
    let visible = 0;
    for (const row of group.querySelectorAll(".operation")) {
      const text = (heading + " " + row.querySelector("summary").textContent).toLowerCase();
      row.hidden = !terms.every(term => text.includes(term));
      if (!row.hidden) visible++;
    }
    group.hidden = !visible;
    matches += visible;
  }
  empty.hidden = matches > 0;
}

search.hidden = false;
search.addEventListener("input", filterEndpoints);
filterEndpoints();
