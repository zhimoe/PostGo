const icons = {
  chevronRight: ["M9 18l6-6-6-6"],
  chevronDown: ["M6 9l6 6 6-6"],
  search: ["M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16z", "M21 21l-4.35-4.35"],
  plus: ["M12 5v14", "M5 12h14"],
  more: ["M5 12h.01", "M12 12h.01", "M19 12h.01"],
  folder: ["M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"],
  collection: ["M12 3 3 8l9 5 9-5-9-5z", "M3 12l9 5 9-5", "M3 16l9 5 9-5"],
  request: ["M6 3h9l4 4v14H6z", "M14 3v5h5", "M9 12h6", "M9 16h4"],
  history: ["M3 12a9 9 0 1 0 3-6.7", "M3 4v5h5", "M12 7v5l3 2"],
  environment: ["M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z", "M3 12h18", "M12 3c2.5 2.4 4 5.5 4 9s-1.5 6.6-4 9c-2.5-2.4-4-5.5-4-9s1.5-6.6 4-9z"],
  httpfile: ["M5 3h9l5 5v13H5z", "M14 3v5h5", "M8 13l-2 2 2 2", "M16 13l2 2-2 2", "M13 12l-2 6"],
  settings: ["M12 15.5a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7z", "M19.4 15a1.7 1.7 0 0 0 .34 1.87l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.7 1.7 0 0 0-1.87-.34 1.7 1.7 0 0 0-1 1.55V21a2 2 0 1 1-4 0v-.09a1.7 1.7 0 0 0-1.11-1.55 1.7 1.7 0 0 0-1.87.34l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.7 1.7 0 0 0 4.6 15a1.7 1.7 0 0 0-1.55-1H3a2 2 0 1 1 0-4h.09a1.7 1.7 0 0 0 1.55-1.11 1.7 1.7 0 0 0-.34-1.87l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.7 1.7 0 0 0 9 4.6a1.7 1.7 0 0 0 1-1.55V3a2 2 0 1 1 4 0v.09a1.7 1.7 0 0 0 1 1.55 1.7 1.7 0 0 0 1.87-.34l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.7 1.7 0 0 0-.34 1.87 1.7 1.7 0 0 0 1.55 1H21a2 2 0 1 1 0 4h-.09a1.7 1.7 0 0 0-1.51 1z"],
  import: ["M12 3v12", "M7 10l5 5 5-5", "M4 19h16"],
  export: ["M12 15V3", "M7 8l5-5 5 5", "M4 19h16"],
  sun: ["M12 17a5 5 0 1 0 0-10 5 5 0 0 0 0 10z", "M12 1v2", "M12 21v2", "M4.2 4.2l1.4 1.4", "M18.4 18.4l1.4 1.4", "M1 12h2", "M21 12h2", "M4.2 19.8l1.4-1.4", "M18.4 5.6l1.4-1.4"],
  moon: ["M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8z"],
  monitor: ["M3 5h18v12H3z", "M8 21h8", "M12 17v4"],
  trash: ["M3 6h18", "M8 6V4h8v2", "M19 6l-1 14H6L5 6", "M10 11v5", "M14 11v5"],
  copy: ["M9 9h11v11H9z", "M5 15H4V4h11v1"],
  edit: ["M12 20h9", "M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"],
  play: ["M7 4l12 8-12 8z"],
  stop: ["M6 6h12v12H6z"],
  save: ["M5 3h11l3 3v15H5z", "M8 3v6h8V3", "M8 21v-7h8v7"],
  close: ["M6 6l12 12", "M18 6L6 18"],
  check: ["M4 12l5 5L20 6"],
  code: ["M8 6l-6 6 6 6", "M16 6l6 6-6 6"],
  terminal: ["M4 5h16v14H4z", "M7 9l3 3-3 3", "M12 15h5"],
  send: ["M22 2L11 13", "M22 2l-7 20-4-9-9-4z"],
  file: ["M6 3h9l4 4v14H6z", "M14 3v5h5"],
  key: ["M15 7a4 4 0 1 1-3.4 6L9 15.6 7 17.6 3 13.6l2-2 2 2 2.6-2.6A4 4 0 0 1 15 7z"],
  variables: ["M8 21s-4-3-4-9 4-9 4-9", "M16 3s4 3 4 9-4 9-4 9", "M15 9l-6 6", "M9 9l6 6"],
  contrast: ["M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z", { d: "M12 3a9 9 0 0 1 0 18z", fill: "currentColor", stroke: false }],
  info: ["M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z", "M12 16v-5", "M12 8h.01"],
  warning: ["M10.3 3.7L1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.7a2 2 0 0 0-3.4 0z", "M12 9v4", "M12 17h.01"],
  refresh: ["M21 12a9 9 0 1 1-2.6-6.4", "M21 3v6h-6"],
  clock: ["M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z", "M12 6v6l4 2"],
  eye: ["M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z", "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z"],
  download: ["M12 3v12", "M7 10l5 5 5-5", "M4 21h16"],
};

export function icon(name, size = 16) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("width", String(size));
  svg.setAttribute("height", String(size));
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.8");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  svg.classList.add("icon");
  const paths = icons[name] || icons.file;
  for (const spec of paths) {
    const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
    if (typeof spec === "string") {
      path.setAttribute("d", spec);
    } else {
      path.setAttribute("d", spec.d);
      if (spec.fill) path.setAttribute("fill", spec.fill);
      if (spec.stroke === false) path.setAttribute("stroke", "none");
    }
    svg.append(path);
  }
  return svg;
}
