import React, { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { version as reactDomVersion } from "react-dom";
import { RouteContext, ThemeContext, sdkVersion, type RouteValue, type ThemeValue } from "@fons/web";

type Range = { min: string; max_exclusive: string };
type Versions = { react: string; react_dom: string; web_sdk: string };
type Manifest = {
  manifest_revision: string; generation: string; binding_revision: string; contract_version: string;
  shared_runtime: { versions: Versions; imports: Record<string, string> };
  plugins: { id: string; entry: string; requires?: unknown; shared_runtime?: Versions }[];
};
type PluginRuntime = { reactIsHostReact: boolean; themeIsHostContext: boolean; routeIsHostContext: boolean; sdkVersion: string };
type LoadedPlugin = { id: string; Component: React.ComponentType; runtime: PluginRuntime };
type PluginEntry = { id: string; loaded: boolean; runtime?: PluginRuntime; reason?: string };

declare global {
  interface Window {
    __fonsReact: typeof React; __fonsTheme: typeof ThemeContext; __fonsRoute: typeof RouteContext; __fonsSdk: string;
    __fonsManifest: Manifest; __fonsReport: PluginEntry[];
    __fonsRequest: (overrides?: Record<string, unknown>) => Promise<{ status: number; body: unknown }>;
    __fonsRefresh: () => Promise<Manifest>;
    __fonsStartDelayedQuery: () => Promise<{ applied: boolean; generation: string }>;
  }
}
window.__fonsReact = React;
window.__fonsTheme = ThemeContext;
window.__fonsRoute = RouteContext;
window.__fonsSdk = sdkVersion;
const versions: Versions = { react: React.version, react_dom: reactDomVersion, web_sdk: sdkVersion };
const parseVersion = (text: string): number[] | null => /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/.test(text) ? text.split(".").map(Number) : null;
const compare = (a: number[], b: number[]): number => a[0] - b[0] || a[1] - b[1] || a[2] - b[2];
const inRange = (value: string, range: Range): boolean => {
  if (!range || typeof range.min !== "string" || typeof range.max_exclusive !== "string") return false;
  const current = parseVersion(value), min = parseVersion(range.min), max = parseVersion(range.max_exclusive);
  return !!current && !!min && !!max && [...current, ...min, ...max].every(Number.isSafeInteger) && compare(min, max) < 0 && compare(current, min) >= 0 && compare(current, max) < 0;
};
function compatibilityFailure(manifest: any): string | null {
  for (const [name, value] of [["react", versions.react], ["web_sdk", versions.web_sdk]]) {
    const range = manifest?.requires?.[name];
    if (!inRange(value, range)) return name + " " + value + " is outside [" + range?.min + ", " + range?.max_exclusive + ")";
  }
  for (const name of ["react", "react_dom", "web_sdk"] as const) {
    if (manifest?.shared_runtime?.[name] !== versions[name]) return "shared runtime tuple mismatch: " + name;
  }
  return null;
}
let etag: string | null = null;
let cachedManifest: Manifest | null = null;
async function fetchManifest(): Promise<Manifest> {
  const response = await fetch("/manifest", { headers: etag ? { "if-none-match": etag } : {} });
  if (response.status === 304 && cachedManifest) return cachedManifest;
  if (!response.ok) throw new Error("manifest request failed with " + response.status);
  const next: Manifest = await response.json();
  for (const name of ["react", "react_dom", "web_sdk"] as const) {
    if (next.shared_runtime?.versions?.[name] !== versions[name]) throw new Error("shared runtime changed; full page refresh required");
  }
  etag = response.headers.get("etag");
  cachedManifest = next;
  return next;
}

function App() {
  const [theme, setTheme] = useState("light");
  const [route, setRoute] = useState(() => window.location.hash.slice(1) || "/");
  const [plugins, setPlugins] = useState<LoadedPlugin[]>([]);
  const [entries, setEntries] = useState<PluginEntry[]>([]);
  const [status, setStatus] = useState("loading");
  const [queryValue, setQueryValue] = useState("none");
  const current = useRef<Manifest | null>(null);
  const sequence = useRef(0);
  const querySequence = useRef(0);
  useEffect(() => {
    const onHash = () => setRoute(window.location.hash.slice(1) || "/");
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  useEffect(() => {
    let cancelled = false;
    const activate = async (next: Manifest) => {
      const load = ++sequence.current;
      current.current = next;
      window.__fonsManifest = next;
      setPlugins([]);
      setQueryValue("none");
      setStatus("loading");
      const loaded: LoadedPlugin[] = [];
      const report: PluginEntry[] = [];
      for (const plugin of next.plugins) {
        try {
          // Validate static contribution metadata before executing its entry.
          if (plugin.id !== "plugin-missing") {
            const reason = compatibilityFailure(plugin);
            if (reason) { report.push({ id: plugin.id, loaded: false, reason }); continue; }
          }
          // The server verifies this entry and every imported chunk before
          // sending any bytes. Import the immutable URL itself, once.
          const response = await fetch(plugin.entry, { method: "HEAD" });
          if (!response.ok) throw new Error("asset request failed with " + response.status);
          const mod = await import(/* @vite-ignore */ plugin.entry);
          const reason = compatibilityFailure(mod.manifest);
          if (reason) report.push({ id: plugin.id, loaded: false, reason });
          else if (mod.manifest.id !== plugin.id || typeof mod.Component !== "function") report.push({ id: plugin.id, loaded: false, reason: "invalid plugin exports" });
          else { loaded.push({ id: plugin.id, Component: mod.Component, runtime: mod.runtime }); report.push({ id: plugin.id, loaded: true, runtime: mod.runtime }); }
        } catch (error) { report.push({ id: plugin.id, loaded: false, reason: "load failed: " + String(error) }); }
      }
      if (!cancelled && sequence.current === load) {
        setPlugins(loaded); setEntries(report); window.__fonsReport = report; setStatus("ready");
      }
    };
    window.__fonsRefresh = async () => {
      const next = await fetchManifest();
      if (current.current?.manifest_revision !== next.manifest_revision) await activate(next);
      return next;
    };
    window.__fonsRequest = async (overrides = {}) => {
      const manifest = current.current;
      if (!manifest) throw new Error("manifest is unavailable");
      const response = await fetch("/api/command", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ client_sdk: sdkVersion, binding_revision: manifest.binding_revision, contract_version: manifest.contract_version, generation: manifest.generation, value: 1, ...overrides }) });
      return { status: response.status, body: await response.json() };
    };
    window.__fonsStartDelayedQuery = async () => {
      const generation = current.current?.generation;
      const request = ++querySequence.current;
      const response = await fetch("/api/query?defer=1");
      if (!response.ok) throw new Error("query request failed with " + response.status);
      const result = await response.json();
      const applied = !cancelled && generation === current.current?.generation && result.generation === generation && request === querySequence.current;
      if (applied) setQueryValue(result.value);
      return { applied, generation: result.generation };
    };
    window.__fonsRefresh().catch((error) => { if (!cancelled) setStatus("failed: " + String(error)); });
    return () => { cancelled = true; ++sequence.current; ++querySequence.current; };
  }, []);
  const themeValue: ThemeValue = { theme, toggle: () => setTheme((value) => value === "light" ? "dark" : "light") };
  const routeValue: RouteValue = { route, navigate: (next) => { window.location.hash = next; } };
  return (
    <ThemeContext.Provider value={themeValue}><RouteContext.Provider value={routeValue}>
      <div id="host"><button id="toggle" onClick={themeValue.toggle}>toggle</button>
        <span id="theme-value">{theme}</span><span id="route-value">{route}</span><span id="query-value">{queryValue}</span>
        <div id="slots">{plugins.map((plugin) => <section key={plugin.id} data-plugin={plugin.id}><plugin.Component /></section>)}</div>
        <pre id="status">{status}</pre><pre id="report">{JSON.stringify(entries)}</pre>
      </div>
    </RouteContext.Provider></ThemeContext.Provider>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
