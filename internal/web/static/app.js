// Progressive enhancement for files: drag-and-drop and picker uploads with
// progress, move prompts, delete confirmations, copy-to-clipboard.
"use strict";

document.addEventListener("DOMContentLoaded", () => {
  const form = document.querySelector("[data-upload]");
  if (form) setUpUpload(form);

  for (const f of document.querySelectorAll("form[data-confirm]")) {
    f.addEventListener("submit", (ev) => {
      if (!confirm(f.dataset.confirm)) ev.preventDefault();
    });
  }

  const moveForm = document.querySelector("[data-move-form]");
  for (const b of document.querySelectorAll("[data-move]")) {
    b.addEventListener("click", () => {
      const from = b.dataset.move;
      const to = prompt("Move or rename to (full path):", from);
      if (!to || to === from) return;
      moveForm.elements.from.value = from;
      moveForm.elements.to.value = to;
      moveForm.submit();
    });
  }

  for (const b of document.querySelectorAll("[data-copy]")) {
    b.addEventListener("click", async () => {
      const input = b.parentElement.querySelector("input");
      try {
        await navigator.clipboard.writeText(input.value);
        b.textContent = "Copied";
      } catch {
        input.select();
      }
    });
  }
  for (const i of document.querySelectorAll("[data-select]")) {
    i.addEventListener("focus", () => i.select());
  }
  for (const a of document.querySelectorAll("[data-back]")) {
    a.addEventListener("click", (ev) => {
      if (history.length > 1) {
        ev.preventDefault();
        history.back();
      }
    });
  }
});

function setUpUpload(form) {
  const picker = form.querySelector("[data-picker]");
  const list = document.querySelector("[data-progress]");
  const max = Number(form.dataset.max);
  let dragDepth = 0;

  picker.addEventListener("change", () => uploadAll([...picker.files]));

  document.addEventListener("dragenter", (ev) => {
    if (!hasFiles(ev)) return;
    dragDepth++;
    document.body.classList.add("dragging");
  });
  document.addEventListener("dragleave", () => {
    if (--dragDepth <= 0) {
      dragDepth = 0;
      document.body.classList.remove("dragging");
    }
  });
  document.addEventListener("dragover", (ev) => {
    if (hasFiles(ev)) ev.preventDefault();
  });
  document.addEventListener("drop", (ev) => {
    if (!hasFiles(ev)) return;
    ev.preventDefault();
    dragDepth = 0;
    document.body.classList.remove("dragging");
    uploadAll([...ev.dataTransfer.files]);
  });

  async function uploadAll(files) {
    let ok = 0;
    for (const file of files) {
      const row = document.createElement("li");
      row.textContent = file.name + " — waiting";
      list.append(row);
      if (file.size > max) {
        row.textContent = file.name + " — too large";
        row.className = "bad";
        continue;
      }
      let res = await send(file, false, row);
      if (res.status === 409 && confirm(file.name + " already exists. Replace it?")) {
        res = await send(file, true, row);
      }
      if (res.status === 201) {
        ok++;
        row.textContent = file.name + " — done";
        row.className = "good";
      } else {
        row.textContent = file.name + " — " + (res.error || "failed (" + res.status + ")");
        row.className = "bad";
      }
    }
    picker.value = "";
    if (ok > 0 && ok === files.length) location.reload();
  }

  function send(file, replace, row) {
    return new Promise((resolve) => {
      const xhr = new XMLHttpRequest();
      xhr.open("POST", form.action + (replace ? "?replace=1" : ""));
      xhr.setRequestHeader("Accept", "application/json");
      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable) {
          row.textContent = file.name + " — " + Math.floor((100 * ev.loaded) / ev.total) + "%";
        }
      };
      xhr.onload = () => {
        let error;
        try {
          error = JSON.parse(xhr.responseText).error;
        } catch {}
        resolve({ status: xhr.status, error });
      };
      xhr.onerror = () => resolve({ status: 0, error: "network error" });
      const body = new FormData();
      body.append("file", file, file.name);
      xhr.send(body);
    });
  }
}

function hasFiles(ev) {
  return ev.dataTransfer && [...ev.dataTransfer.types].includes("Files");
}
