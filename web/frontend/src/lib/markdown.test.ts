import { describe, expect, it } from 'vitest';
import { renderSafeMarkdown } from './markdown';

describe('renderSafeMarkdown', () => {
  it('renders headings, bold, inline code, lists, blockquotes, and tables cleanly', () => {
    const md = [
      '# Title',
      '',
      'Intro with **bold** and `code`.',
      '',
      '| Stage | Owner |',
      '|---|---|',
      '| Pack | Agent |',
      '',
      '- Item one',
      '- Item two',
      '',
      '> Helpful note'
    ].join('\n');

    const html = renderSafeMarkdown(md);
    expect(html).toContain('<h1 class="okuri-md-h1">Title</h1>');
    expect(html).toContain('<strong>bold</strong>');
    expect(html).toContain('<code class="okuri-md-code">code</code>');
    expect(html).toContain('<th>Stage</th>');
    expect(html).toContain('<td>Agent</td>');
    expect(html).toContain('<li>Item one</li>');
    expect(html).toContain('<blockquote class="okuri-md-quote">Helpful note</blockquote>');
  });

  it('escapes raw HTML tags and script payloads to prevent XSS', () => {
    const malicious = '# <script>alert(1)</script>\n\n<img src=x onerror=alert(2)> **safe**';
    const html = renderSafeMarkdown(malicious);
    expect(html).not.toContain('<script>');
    expect(html).not.toContain('<img');
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;');
    expect(html).toContain('&lt;img src=x onerror=alert(2)&gt;');
    expect(html).toContain('<strong>safe</strong>');
  });

  it('renders mermaid flowchart LR blocks as a visual step pipeline with XSS escaping', () => {
    const md = [
      '```mermaid',
      'flowchart LR',
      '    A[1. Create Shipment\\nItems & <Incoterm>] --> B[2. Pick & Pack\\nBoxes & Weight]',
      '```'
    ].join('\n');
    const html = renderSafeMarkdown(md);
    expect(html).toContain('okuri-md-flow');
    expect(html).toContain('1. Create Shipment');
    expect(html).toContain('Items &amp; &lt;Incoterm&gt;');
    expect(html).toContain('2. Pick &amp; Pack');
    expect(html).not.toContain('flowchart LR');
  });

  it('preserves ordered list numbering across continuation paragraphs, blockquotes, and nested sub-lists', () => {
    const md = [
      '1. **First step**',
      '   Indented continuation paragraph.',
      '2. **Second step**',
      '   > **Formula** = `L * W * H / 5000`',
      '   - Sub-bullet A',
      '   - Sub-bullet B',
      '3. **Third step**'
    ].join('\n');
    const html = renderSafeMarkdown(md);
    // Must stay inside ONE single <ol> with 3 top-level <li> elements (never resetting to 1.)
    expect(html.match(/<ol /g)?.length).toBe(1);
    expect(html).toContain('okuri-md-li-cont');
    expect(html).toContain('Sub-bullet A');
    expect(html).toContain('Third step');
  });
});
