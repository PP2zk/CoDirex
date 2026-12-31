// Run only the bundled engine. The result is a static bitmap, never interactive HTML.
mermaid.initialize({
  startOnLoad: false, securityLevel: "strict", htmlLabels: false,
  maxTextSize: 50000, maxEdges: 500, suppressErrorRendering: true,
  theme: "base", fontFamily: "sans-serif",
  themeVariables: {
    primaryColor: "#deeee8", primaryTextColor: "#172421", primaryBorderColor: "#488b7c",
    lineColor: "#426a62", clusterBkg: "#f4f8f6", clusterBorder: "#96bcb2",
    secondaryColor: "#f0f2ef", tertiaryColor: "#ffffff", background: "#ffffff"
  }
});
async function drawDiagram(source, token) {
  window.result = "";
  try {
    const {svg} = await mermaid.render("diagram" + token, source);
    const root = new DOMParser().parseFromString(svg, "image/svg+xml").documentElement;
    if (root.localName !== "svg") throw Error();
    const {width, height} = root.viewBox.baseVal;
    if (!(width > 0 && height > 0)) throw Error();
    const scale = Math.min(3, 4096 / Math.max(width,height), Math.sqrt(2000000 / (width*height)));
    const canvas = document.createElement("canvas");
    canvas.width = Math.ceil(width * scale);
    canvas.height = Math.ceil(height * scale);
    root.style.maxWidth = "none";
    root.setAttribute("width", canvas.width);
    root.setAttribute("height", canvas.height);
    const img = new Image();
    img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(new XMLSerializer().serializeToString(root));
    await img.decode();
    const ctx = canvas.getContext("2d");
    ctx.fillStyle = "white";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(img, 0, 0);
    window.result = canvas.toDataURL("image/png").split(",")[1];
  } catch (_) {
    window.result = "";
  }
  document.title = "done" + token;
}
