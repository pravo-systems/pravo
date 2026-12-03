// The caption of a card: the first sentence of the note that an author wrote for a resource or a group, set on at most
// two lines of the card. It is plain arithmetic on characters (the face is monospaced), so the layout and the tests need
// no browser.

// wrapCaption sets text on two lines of at most w1 and w2 characters. It breaks between words, and when the text needs
// more than two lines it ends the second at a word with an ellipsis. Only a single word that is longer than its line is
// cut inside, with an ellipsis, since nothing else fits it. It returns {lines, cut}: cut says that words were left out.
export function wrapCaption(text, w1, w2 = w1) {
  const words = String(text || '').split(/\s+/).filter(Boolean);
  const lines = [];
  let i = 0;
  for (const room of [w1, w2]) {
    if (i >= words.length) break;
    const last = room === w2 && lines.length === 1;
    let line = '';
    while (i < words.length) {
      const next = line ? line + ' ' + words[i] : words[i];
      if (next.length <= room) { line = next; i++; continue; }
      break;
    }
    if (!line) {
      // one word wider than the line: cut it
      line = words[i].slice(0, Math.max(1, room - 1)) + '…';
      i++;
      lines.push(line);
      if (last) return { lines, cut: i < words.length };
      continue;
    }
    if (last && i < words.length) {
      // the rest does not fit: the line ends at a word, with the ellipsis
      const w = line.split(' ');
      while (w.length > 1 && w.join(' ').length + 1 > room) w.pop();
      line = w.join(' ');
      if (line.length + 1 > room) line = line.slice(0, Math.max(1, room - 1));
      line = line.replace(/[\s.,;:!?-]+$/, '') + '…';
      lines.push(line);
      return { lines, cut: true };
    }
    lines.push(line);
  }
  return { lines, cut: i < words.length };
}

// fitLine sets text on one line of at most room characters: whole when it fits, else cut at a word with an ellipsis, and ''
// when not even one word with its ellipsis fits (a caption that is a few letters wide is no caption).
export function fitLine(text, room) {
  const t = String(text || '').replace(/\s+/g, ' ').trim();
  if (t.length <= room) return t;
  if (room < 6) return '';
  const head = t.slice(0, room - 1);
  const cut = head.lastIndexOf(' ');
  // the word that the cut falls in is dropped, unless the cut falls at a word's end
  const keep = t[room - 1] === ' ' ? head : cut > 0 ? head.slice(0, cut) : '';
  const line = keep.replace(/[\s.,;:!?-]+$/, '');
  return line ? line + '…' : '';
}
