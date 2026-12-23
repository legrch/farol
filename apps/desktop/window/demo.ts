// The page of one `--demo` task: a static synthetic document in a data URL. It
// has no script and no server behind it, so nothing on it runs or asks.

function escapeHtml(value: string): string {
  return value
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

export function demoPage(label: string): string {
  const title = escapeHtml(label);
  return `data:text/html;charset=utf-8,${encodeURIComponent(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<title>${title}</title>
<style>body{margin:0;padding:34px 48px;font-family:system-ui,sans-serif;background:#10202a;color:#dde8e6}p{color:#91a5a4}</style>
</head>
<body>
<h1>${title}</h1>
<p>Synthetic demo task. Nothing runs here.</p>
</body>
</html>
`)}`;
}
