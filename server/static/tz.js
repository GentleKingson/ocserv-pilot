(() => {
  let tz;
  try {
    tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  } catch {
    return;
  }
  if (!tz || tz.length > 64) return;
  const cookie = `__Host-tz=${encodeURIComponent(tz)}`;
  const hasCookie = () => document.cookie.split("; ").includes(cookie);
  if (!hasCookie()) {
    document.cookie = `${cookie}; Path=/; Max-Age=31536000; SameSite=Lax; Secure`;
  }
  const rendered = document.documentElement.dataset.tz;
  if (!rendered || rendered === tz) {
    try {
      sessionStorage.removeItem("ocpilot.tz.sync");
    } catch {}
    return;
  }
  if (new URLSearchParams(location.search).has("tz") || !hasCookie()) return;
  try {
    if (sessionStorage.getItem("ocpilot.tz.sync") === tz) return;
    sessionStorage.setItem("ocpilot.tz.sync", tz);
  } catch {
    return;
  }
  location.reload();
})();
