"use strict";
// Says why a picture, a video or a sound is not shown, and draws the HEIC pictures of a page: the browser decodes their
// tiles, which are HEVC pictures, and this puts them in their place. It stands before the files of the page, to miss no
// failure of one, and is told no text of the case.
(() => {
  const whyNot = (r) => {
    if (r.headers.get("Minutiae-Integrity")) return "INTEGRITY FAILURE: the bytes of this file are not those that were recorded, so it is not shown.";
    return r.status === 415 ? "This file is of no format that is shown." : "The file could not be read (" + r.status + ").";
  };
  const say = (el, text) => {
    const says = el.closest("figure").querySelector(".says");
    says.textContent = text;
    says.className = "says why";
  };
  // failures and the start of a video do not bubble: they are seen on their way down
  document.addEventListener("error", async (e) => {
    const el = e.target;
    if (!["IMG", "VIDEO", "AUDIO"].includes(el.tagName) || !el.closest("figure")) return;
    const at = el.currentTime; // of a video or a sound
    let text = "The browser cannot show this file: it is damaged, or of a format that this browser does not read.";
    try {
      const r = await fetch(el.src, {headers: {Range: "bytes=0-0"}});
      if (!r.ok) {
        text = whyNot(r);
      } else if (at > 0) {
        say(el, "It broke off at " + at.toFixed(1) + " seconds: what follows is damaged or could not be read. What is before can be played again.");
        el.load(); // after a failure a player plays nothing more, not even what it has shown
        return;
      }
    } catch {
      text = "The file could not be read: the window has no answer.";
    }
    say(el, text);
    el.remove(); // an empty player looks like a video that waits
  }, true);
  document.addEventListener("loadedmetadata", (e) => {
    if (e.target.tagName === "VIDEO" && !e.target.videoWidth) say(e.target, "Only the sound is played: this browser cannot read the pictures of this video, or it has none.");
  }, true);

  const bytes = async (r) => new Uint8Array(await r.arrayBuffer());
  const ask = async (address) => {
    const r = await fetch(address);
    if (!r.ok) throw new Error(whyNot(r));
    return r;
  };
  const draw = async (canvas) => {
    const address = "/heic?id=" + canvas.dataset.heic;
    const p = await (await ask(address)).json();
    const set = {codec: p.codec, codedWidth: p.tileWidth, codedHeight: p.tileHeight, description: Uint8Array.from(atob(p.config), (c) => c.charCodeAt(0))};
    if (p.colour) set.colorSpace = p.colour; // a browser would guess those of a television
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
    let drawn = 0, odd = 0, failed = null;
    const spare = p.sizes.length === 1 ? 1 : 0; // HEVC cuts most pictures to even sizes only; beside another tile a pixel more would show
    const fits = (is, stated) => is >= stated && is <= stated + spare;
    const decoder = new VideoDecoder({
      output: (frame) => {
        if (!fits(frame.displayWidth, p.tileWidth) || !fits(frame.displayHeight, p.tileHeight)) odd++;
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
    if (odd) throw new Error("Its parts have another size than the file states: they may be in the wrong place.");
    return p.width + " x " + p.height + " pixels" + (less > 1 ? ", shown at 1/" + less + " of its size." : ".") + (p.colourKnown ? "" : " Its colours can be a little off: how they are meant could not be read.");
  };
  // one at a time, each when it is near the part of the page that is seen: a photo takes much memory while it is drawn
  let last = Promise.resolve();
  const show = async (canvas) => {
    try {
      canvas.closest("figure").querySelector(".says").textContent = "Drawn by the browser from the HEIC original: " + await draw(canvas);
    } catch (e) {
      say(canvas, "Not shown, or not whole: " + e.message);
    }
  };
  const seen = new IntersectionObserver((all) => {
    for (const x of all) {
      if (!x.isIntersecting) continue;
      seen.unobserve(x.target);
      last = last.then(() => show(x.target));
    }
  }, {rootMargin: "400px"});
  document.addEventListener("DOMContentLoaded", () => {
    for (const canvas of document.querySelectorAll("canvas[data-heic]")) seen.observe(canvas);
  });
})();
