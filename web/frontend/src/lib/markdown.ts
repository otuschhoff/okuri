function escapeHTML(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function renderInline(escaped: string): string {
  let out = escaped;
  // Inline code first so emphasis markers inside code spans are untouched.
  out = out.replace(/`([^`]+)`/g, '<code class="okuri-md-code">$1</code>');
  // Bold (**text**)
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  // Italic (*text*)
  out = out.replace(/(^|[^*])\*([^*]+)\*(?!\*)/g, '$1<em>$2</em>');
  return out;
}

function indentOf(line: string): number {
  let n = 0;
  while (n < line.length && (line[n] === ' ' || line[n] === '\t')) {
    n += line[n] === '\t' ? 2 : 1;
  }
  return n;
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim();
  return /^\|?[\s:-]+\|[\s|:-]*$/.test(trimmed) && trimmed.includes('-');
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '');
  return trimmed.split('|').map((cell) => renderInline(escapeHTML(cell.trim())));
}

/**
 * Renders simple `flowchart LR` / `graph LR` Mermaid blocks as an accessible,
 * CSP-safe horizontal visual step pipeline with XSS-escaped step labels.
 * Returns null if the block does not match a linear node-edge flow so the caller
 * falls back cleanly to a regular `<pre><code>` block.
 */
function tryRenderMermaidFlow(rawLines: string[]): string | null {
  const nonEmpty = rawLines.map((l) => l.trim()).filter(Boolean);
  if (nonEmpty.length < 2 || !/^(flowchart|graph)\s+(LR|TB|TD)\b/i.test(nonEmpty[0])) {
    return null;
  }
  const nodes = new Map<string, string>();
  const order: string[] = [];
  const nodeRe = /([A-Za-z0-9_]+)\[([^\]]+)\]/g;

  for (const line of nonEmpty.slice(1)) {
    let match: RegExpExecArray | null;
    while ((match = nodeRe.exec(line)) !== null) {
      const id = match[1];
      const label = match[2];
      if (!nodes.has(id)) {
        order.push(id);
      }
      nodes.set(id, label);
    }
  }
  if (order.length < 2) return null;

  const cards = order.map((id) => {
    const rawLabel = nodes.get(id) ?? id;
    const parts = rawLabel.split(/\\n|<br\s*\/?>/i).map((p) => p.trim()).filter(Boolean);
    const title = renderInline(escapeHTML(parts[0] ?? rawLabel));
    const sub = parts.length > 1 ? renderInline(escapeHTML(parts.slice(1).join(' · '))) : '';
    return `<div class="okuri-md-flow-node"><div class="okuri-md-flow-title">${title}</div>${
      sub ? `<div class="okuri-md-flow-sub">${sub}</div>` : ''
    }</div>`;
  });

  return `<div class="okuri-md-flow" role="list">${cards.join('<span class="okuri-md-flow-arrow" aria-hidden="true">→</span>')}</div>`;
}

function renderListBlock(
  lines: string[],
  startIdx: number,
  ordered: boolean,
  baseIndent: number
): { html: string; nextIdx: number } {
  const itemRe = ordered ? /^(\d+)\.\s+(.+)$/ : /^[-*]\s+(.+)$/;
  let i = startIdx;
  let startNum = 1;
  let first = true;
  const items: string[] = [];

  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();
    if (!trimmed) {
      // Peek ahead: keep the same list going if the next non-blank line continues
      // this list (same indent + same list marker) OR is indented inside the current item.
      let k = i + 1;
      while (k < lines.length && lines[k].trim() === '') k++;
      if (k >= lines.length) {
        i = k;
        break;
      }
      const nextInd = indentOf(lines[k]);
      const nextTrim = lines[k].trim();
      if (nextInd === baseIndent && itemRe.test(nextTrim)) {
        i = k;
        continue;
      }
      if (nextInd > baseIndent && items.length > 0) {
        i = k;
        continue;
      }
      break;
    }

    const ind = indentOf(line);
    if (ind < baseIndent) break;

    if (ind === baseIndent) {
      const m = itemRe.exec(trimmed);
      if (!m) break;
      if (ordered && first) {
        const parsed = Number.parseInt(m[1], 10);
        if (Number.isFinite(parsed) && parsed > 0) startNum = parsed;
      }
      first = false;
      const bodyText = ordered ? m[2] : m[1];
      const parts: string[] = [renderInline(escapeHTML(bodyText))];
      i++;

      // Consume any indented continuation lines, nested lists, or blockquotes belonging to this <li>.
      while (i < lines.length) {
        const subRaw = lines[i];
        const subTrim = subRaw.trim();
        if (!subTrim) {
          let k = i + 1;
          while (k < lines.length && lines[k].trim() === '') k++;
          if (k < lines.length && indentOf(lines[k]) > baseIndent) {
            i = k;
            continue;
          }
          break;
        }
        const subInd = indentOf(subRaw);
        if (subInd <= baseIndent) break;

        if (/^[-*]\s+/.test(subTrim)) {
          const nested = renderListBlock(lines, i, false, subInd);
          parts.push(nested.html);
          i = nested.nextIdx;
          continue;
        }
        if (/^\d+\.\s+/.test(subTrim)) {
          const nested = renderListBlock(lines, i, true, subInd);
          parts.push(nested.html);
          i = nested.nextIdx;
          continue;
        }
        if (subTrim.startsWith('>')) {
          const qLines: string[] = [];
          while (i < lines.length && lines[i].trim().startsWith('>')) {
            qLines.push(renderInline(escapeHTML(lines[i].trim().replace(/^>\s?/, ''))));
            i++;
          }
          parts.push(`<blockquote class="okuri-md-quote">${qLines.join('<br />')}</blockquote>`);
          continue;
        }
        // Indented continuation paragraph inside this list item.
        const pLines: string[] = [];
        while (
          i < lines.length &&
          lines[i].trim() !== '' &&
          indentOf(lines[i]) > baseIndent &&
          !/^[-*]\s+/.test(lines[i].trim()) &&
          !/^\d+\.\s+/.test(lines[i].trim()) &&
          !lines[i].trim().startsWith('>')
        ) {
          pLines.push(renderInline(escapeHTML(lines[i].trim())));
          i++;
        }
        parts.push(`<div class="okuri-md-li-cont">${pLines.join(' ')}</div>`);
      }

      items.push(`<li>${parts.join('')}</li>`);
      continue;
    }

    break;
  }

  if (ordered) {
    const startAttr = startNum > 1 ? ` start="${startNum}"` : '';
    return { html: `<ol class="okuri-md-ol"${startAttr}>${items.join('')}</ol>`, nextIdx: i };
  }
  return { html: `<ul class="okuri-md-ul">${items.join('')}</ul>`, nextIdx: i };
}

/**
 * Renders trusted/embedded markdown guides to strictly escaped, XSS-safe HTML.
 * All raw HTML tags in the input are entity-escaped before markdown formatting
 * is applied, preventing any script/event-handler injection.
 */
export function renderSafeMarkdown(markdown: string): string {
  const lines = (markdown ?? '').replace(/\r\n/g, '\n').split('\n');
  const html: string[] = [];

  let i = 0;
  while (i < lines.length) {
    const rawLine = lines[i];
    const trimmed = rawLine.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    // Fenced code / mermaid block
    if (trimmed.startsWith('```')) {
      const langRaw = trimmed.slice(3).trim();
      const lang = escapeHTML(langRaw);
      const rawCodeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
        rawCodeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      if (langRaw.toLowerCase() === 'mermaid') {
        const flowHTML = tryRenderMermaidFlow(rawCodeLines);
        if (flowHTML) {
          html.push(flowHTML);
          continue;
        }
      }
      html.push(
        `<pre class="okuri-md-pre" data-lang="${lang}"><code>${rawCodeLines.map(escapeHTML).join('\n')}</code></pre>`
      );
      continue;
    }

    // Horizontal rule
    if (/^[-*_]{3,}$/.test(trimmed)) {
      html.push('<hr class="okuri-md-hr" />');
      i++;
      continue;
    }

    // Headings
    const headingMatch = /^(#{1,4})\s+(.+)$/.exec(trimmed);
    if (headingMatch) {
      const level = headingMatch[1].length;
      html.push(`<h${level} class="okuri-md-h${level}">${renderInline(escapeHTML(headingMatch[2]))}</h${level}>`);
      i++;
      continue;
    }

    // Display math block ($$...$$)
    if (trimmed.startsWith('$$') && trimmed.endsWith('$$') && trimmed.length > 4) {
      const expr = escapeHTML(trimmed.slice(2, -2).trim());
      html.push(`<div class="okuri-md-formula"><code>${expr}</code></div>`);
      i++;
      continue;
    }

    // Blockquote
    if (trimmed.startsWith('>')) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith('>')) {
        quoteLines.push(renderInline(escapeHTML(lines[i].trim().replace(/^>\s?/, ''))));
        i++;
      }
      html.push(`<blockquote class="okuri-md-quote">${quoteLines.join('<br />')}</blockquote>`);
      continue;
    }

    // Markdown table
    if (trimmed.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const headers = splitTableRow(rawLine);
      i += 2;
      const bodyRows: string[][] = [];
      while (i < lines.length && lines[i].trim().includes('|') && lines[i].trim() !== '') {
        bodyRows.push(splitTableRow(lines[i]));
        i++;
      }
      const thead = `<thead><tr>${headers.map((h) => `<th>${h}</th>`).join('')}</tr></thead>`;
      const tbody = `<tbody>${bodyRows
        .map((r) => `<tr>${r.map((c) => `<td>${c}</td>`).join('')}</tr>`)
        .join('')}</tbody>`;
      html.push(`<div class="okuri-md-table-wrap"><table class="okuri-md-table">${thead}${tbody}</table></div>`);
      continue;
    }

    // Unordered list (supports nested lists & indented continuations)
    if (/^[-*]\s+/.test(trimmed)) {
      const res = renderListBlock(lines, i, false, indentOf(rawLine));
      html.push(res.html);
      i = res.nextIdx;
      continue;
    }

    // Ordered list (supports nested lists, continuations, and explicit start numbers)
    if (/^\d+\.\s+/.test(trimmed)) {
      const res = renderListBlock(lines, i, true, indentOf(rawLine));
      html.push(res.html);
      i = res.nextIdx;
      continue;
    }

    // Paragraph
    const para: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !lines[i].trim().startsWith('#') &&
      !lines[i].trim().startsWith('```') &&
      !lines[i].trim().startsWith('>') &&
      !/^[-*]\s+/.test(lines[i].trim()) &&
      !/^\d+\.\s+/.test(lines[i].trim()) &&
      !/^[-*_]{3,}$/.test(lines[i].trim())
    ) {
      para.push(renderInline(escapeHTML(lines[i].trim())));
      i++;
    }
    html.push(`<p class="okuri-md-p">${para.join(' ')}</p>`);
  }

  return html.join('\n');
}
