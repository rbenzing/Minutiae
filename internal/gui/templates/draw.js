"use strict";
// Draws the HEIC pictures of a page. The browser decodes the tiles, which are HEVC pictures; this puts them in their place.
(async () => {
  const bytes = async (r) => new Uint8Array(await r.arrayBuffer());
  const ask = async (address) => {
    const r = await fetch(address);
    if (!r.ok) throw new Error(await r.text());
    return r;
  };
  const draw = async (canvas) => {
    const address = "/heic?id=" + canvas.dataset.heic;
    const p = await (await ask(address)).json();
    const set = {codec: p.codec, codedWidth: p.tileWidth, codedHeight: p.tileHeight, description: Uint8Array.from(atob(p.config), (c) => c.charCodeAt(0))};
    if (!("VideoDecoder" in window) || !(await VideoDecoder.isConfigSupported(set)).supported) {
      throw new Error("This browser cannot decode HEVC, the format inside this HEIC picture.");
    }
    const data = await bytes(await ask(address + "&data=yes"));
    let w = p.width, h = p.height, m = new DOMMatrix();
    for (const turn of p.turns) {
      const n = Number(turn.slice(-1));
      if (turn.startsWith("rotate-")) {
        for (let i = 0; i < n; i++) {
          m = new DOMMatrix([0, -1, 1, 0, 0, w]).multiply(m);
          [w, h] = [h, w];
        }
      } else {
        m = new DOMMatrix(n === 0 ? [1, 0, 0, -1, 0, h] : [-1, 0, 0, 1, w, 0]).multiply(m);
      }
    }
    let less = 1; // a power of two, as the sizes of tiles are: other edges fall between pixels and show as lines
    while (Math.max(w, h) / less > (canvas.dataset.small ? 640 : 4096)) less *= 2;
    canvas.width = Math.ceil(w / less);
    canvas.height = Math.ceil(h / less);
    const on = canvas.getContext("2d");
    on.setTransform(new DOMMatrix([1 / less, 0, 0, 1 / less, 0, 0]).multiply(m));
    let drawn = 0, failed = null;
    const decoder = new VideoDecoder({
      output: (frame) => {
        on.drawImage(frame, (frame.timestamp % p.columns) * p.tileWidth, Math.floor(frame.timestamp / p.columns) * p.tileHeight);
        frame.close();
        drawn++;
      },
      error: (e) => { failed = e; },
    });
    try {
      decoder.configure(set);
      let at = 0;
      for (const [i, size] of p.sizes.entries()) {
        decoder.decode(new EncodedVideoChunk({type: "key", timestamp: i, data: data.subarray(at, at + size)}));
        at += size;
      }
      await decoder.flush();
    } catch (e) {
      failed = failed || e;
    }
    if (decoder.state !== "closed") decoder.close();
    if (drawn !== p.sizes.length) {
      throw new Error("Only " + drawn + " of " + p.sizes.length + " parts of this picture could be decoded" + (failed ? ": " + failed.message : "."));
    }
    return p.width + " x " + p.height + " pixels" + (less > 1 ? ", shown at 1/" + less + " of its size." : ".");
  };
  // one at a time, each when it is near the part of the page that is seen: a photo takes much memory while it is drawn
  let last = Promise.resolve();
  const show = async (canvas) => {
    const says = canvas.parentElement.querySelector(".drawn");
    try {
      says.textContent = "Drawn by the browser from the HEIC original: " + await draw(canvas);
    } catch (e) {
      says.textContent = "Not shown, or not whole: " + e.message;
      says.className = "why";
    }
  };
  const seen = new IntersectionObserver((all) => {
    for (const x of all) {
      if (!x.isIntersecting) continue;
      seen.unobserve(x.target);
      last = last.then(() => show(x.target));
    }
  }, {rootMargin: "400px"});
  for (const canvas of document.querySelectorAll("canvas[data-heic]")) seen.observe(canvas);
})();
