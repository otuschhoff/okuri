function neutralizeCSVCell(raw: string): string {
  const s = raw ?? '';
  const safe = /^[=+\-@\t\r]/.test(s) ? `'${s}` : s;
  if (/[",\r\n]/.test(safe)) {
    return `"${safe.replace(/"/g, '""')}"`;
  }
  return safe;
}

export function downloadCSV(filename: string, headers: string[], rows: string[][]): void {
  const lines = [
    headers.map(neutralizeCSVCell).join(','),
    ...rows.map((r) => r.map(neutralizeCSVCell).join(','))
  ];
  triggerDownload(filename, new Blob([lines.join('\r\n') + '\r\n'], { type: 'text/csv;charset=utf-8' }));
}

export function downloadJSON(filename: string, headers: string[], rows: string[][]): void {
  const objects = rows.map((r) => {
    const obj: Record<string, string> = {};
    headers.forEach((h, i) => {
      obj[h] = r[i] ?? '';
    });
    return obj;
  });
  triggerDownload(
    filename,
    new Blob([JSON.stringify(objects, null, 2) + '\n'], { type: 'application/json;charset=utf-8' })
  );
}

function triggerDownload(filename: string, blob: Blob): void {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
