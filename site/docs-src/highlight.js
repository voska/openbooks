// Restrained 4-color syntax tokenizer matching books.cash tokens:
// base (--ink), flags/keys (--accent), strings (--ink-2), comments (--ink-3).

export function escapeHtml(str) {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

function span(cls, text) {
  return `<span class="${cls}">${escapeHtml(text)}</span>`;
}

function highlightBashLine(line) {
  // Full-line comment
  if (/^\s*#/.test(line)) {
    return span('tok-comment', line);
  }
  let out = '';
  let i = 0;
  const n = line.length;
  while (i < n) {
    const ch = line[i];
    // Inline comment (preceded by whitespace)
    if (ch === '#' && (i === 0 || /\s/.test(line[i - 1]))) {
      out += span('tok-comment', line.slice(i));
      break;
    }
    // Single or double quoted string
    if (ch === '"' || ch === "'") {
      const quote = ch;
      let j = i + 1;
      while (j < n) {
        if (line[j] === '\\' && quote === '"' && j + 1 < n) {
          j += 2;
          continue;
        }
        if (line[j] === quote) {
          j += 1;
          break;
        }
        j += 1;
      }
      out += span('tok-str', line.slice(i, j));
      i = j;
      continue;
    }
    // CLI flag (--flag or -f) at word boundary
    if (ch === '-' && (i === 0 || /\s/.test(line[i - 1]))) {
      const m = line.slice(i).match(/^--?[a-zA-Z0-9][a-zA-Z0-9_-]*/);
      if (m) {
        out += span('tok-key', m[0]);
        i += m[0].length;
        continue;
      }
    }
    // Environment variable ($FOO or ${FOO})
    if (ch === '$' && i + 1 < n && /[A-Za-z_{]/.test(line[i + 1])) {
      const m = line.slice(i).match(/^\$(?:\{[A-Za-z_][A-Za-z0-9_]*\}|[A-Za-z_][A-Za-z0-9_]*)/);
      if (m) {
        out += span('tok-key', m[0]);
        i += m[0].length;
        continue;
      }
    }
    out += escapeHtml(ch);
    i += 1;
  }
  return out;
}

function highlightJSON(code) {
  return code
    .split('\n')
    .map((line) => {
      let out = '';
      let i = 0;
      const n = line.length;
      while (i < n) {
        if (line[i] === '"') {
          let j = i + 1;
          while (j < n) {
            if (line[j] === '\\' && j + 1 < n) {
              j += 2;
              continue;
            }
            if (line[j] === '"') {
              j += 1;
              break;
            }
            j += 1;
          }
          const token = line.slice(i, j);
          const rest = line.slice(j);
          if (/^\s*:/.test(rest)) {
            out += span('tok-key', token);
          } else {
            out += span('tok-str', token);
          }
          i = j;
          continue;
        }
        out += escapeHtml(line[i]);
        i += 1;
      }
      return out;
    })
    .join('\n');
}

function highlightCSS(code) {
  return code
    .split('\n')
    .map((line) => {
      if (/^\s*\/\*/.test(line)) return span('tok-comment', line);
      const m = line.match(/^(\s*)(--?[a-zA-Z0-9_-]+)(\s*:\s*)(.+?)(;?)$/);
      if (m) {
        return `${escapeHtml(m[1])}${span('tok-key', m[2])}${escapeHtml(m[3])}${span('tok-str', m[4])}${escapeHtml(m[5])}`;
      }
      return escapeHtml(line);
    })
    .join('\n');
}

function highlightYAMLorTOML(code) {
  return code
    .split('\n')
    .map((line) => {
      if (/^\s*#/.test(line)) return span('tok-comment', line);
      // Section header [profile.foo]
      if (/^\s*\[.+\]\s*$/.test(line)) return span('tok-key', line);
      // Key: value or key = value
      const m = line.match(/^(\s*-?\s*)([a-zA-Z0-9_.-]+)(\s*[:=])(.*)$/);
      if (m) {
        const val = m[4];
        const commentIdx = val.search(/\s+#/);
        if (commentIdx >= 0) {
          const valPart = val.slice(0, commentIdx);
          const comPart = val.slice(commentIdx);
          return `${escapeHtml(m[1])}${span('tok-key', m[2])}${escapeHtml(m[3])}${span('tok-str', valPart)}${span('tok-comment', comPart)}`;
        }
        return `${escapeHtml(m[1])}${span('tok-key', m[2])}${escapeHtml(m[3])}${span('tok-str', val)}`;
      }
      return escapeHtml(line);
    })
    .join('\n');
}

function highlightSQL(code) {
  const kwRe = /\b(SELECT|UPDATE|DELETE|INSERT|INTO|SET|WHERE|AND|OR|FROM|VALUES|LIMIT|ORDER|BY|GROUP|AS|JOIN|ON|BEGIN|COMMIT)\b/g;
  return code
    .split('\n')
    .map((line) => {
      if (/^\s*--/.test(line)) return span('tok-comment', line);
      let out = '';
      let i = 0;
      while (i < line.length) {
        if (line[i] === "'") {
          let j = i + 1;
          while (j < line.length && line[j] !== "'") j += 1;
          if (j < line.length) j += 1;
          out += span('tok-str', line.slice(i, j));
          i = j;
          continue;
        }
        let j = i;
        while (j < line.length && line[j] !== "'") j += 1;
        const seg = escapeHtml(line.slice(i, j)).replace(kwRe, '<span class="tok-key">$1</span>');
        out += seg;
        i = j;
      }
      return out;
    })
    .join('\n');
}

export function highlightCode(code, lang = '') {
  const l = String(lang || '').toLowerCase().trim();
  if (l === 'bash' || l === 'sh' || l === 'shell' || l === 'zsh') {
    return code.split('\n').map(highlightBashLine).join('\n');
  }
  if (l === 'json' || l === 'jsonc') {
    return highlightJSON(code);
  }
  if (l === 'css') {
    return highlightCSS(code);
  }
  if (l === 'yaml' || l === 'yml' || l === 'toml' || l === 'env' || l === 'ini') {
    return highlightYAMLorTOML(code);
  }
  if (l === 'sql') {
    return highlightSQL(code);
  }
  return escapeHtml(code);
}
