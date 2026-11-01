import React, { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { RouteContext, ThemeContext, sdkVersion, type RouteValue, type ThemeValue } from "@fons/web";

type Range = { min: string; max_exclusive: string };
type Requirements = { react?: Range; web_sdk?: Range };

type PluginRuntime = {
  reactIsHostReact: boolean;
  themeIsHostContext: boolean;
  routeIsHostContext: boolean;
  sdkVersion: string;
};

type LoadedPlugin = { id: string; Component: React.ComponentType; runtime: PluginRuntime };
type PluginEntry = { id: string; loaded: boolean; runtime?: PluginRuntime; reason?: string };

declare global {
  interface Window {
    __fonsReact: typeof React;
    __fonsTheme: typeof ThemeContext;
    __fonsRoute: typeof RouteContext;
    __fonsSdk: string;
    __fonsReport: PluginEntry[];
    __fonsRequest: (clientSdk: string) => { ok: boolean; code: string };
  }
}

window.__fonsReact = React;
window.__fonsTheme = ThemeContext;
window.__fonsRoute = RouteContext;
window.__fonsSdk = sdkVersion;

const PLUGIN_IDS = ["plugin-a", "plugin-b", "plugin-mismatch", "plugin-future", "plugin-tampered", "plugin-missing"];

const parseVersion = (value: string): [number, number, number] => {
  const match = /^([0-9]+)\.([0-9]+)\.([0-9]+)$/.exec(value);
  if (!match) return [-1, -1, -1];
  return [Number(match[1]), Number(match[2]), Number(match[3])];
};

const compareVersion = (a: [number, number, number], b: [number, number, number]): number =>
  a[0] - b[0] || a[1] - b[1] || a[2] - b[2];

const inRange = (version: string, range: Range): boolean => {
  if (!range || typeof range.min !== "string" || typeof range.max_exclusive !== "string") return false;
  const current = parseVersion(version);
  const min = parseVersion(range.min);
  const max = parseVersion(range.max_exclusive);
  if (current[0] < 0 || min[0] < 0 || max[0] < 0) return false;
  if (compareVersion(min, max) >= 0) return false;
  return compareVersion(current, min) >= 0 && compareVersion(current, max) < 0;
};

const requirementFailure = (requirements: Requirements, reactVersion: string): string | null => {
  if (!requirements || !requirements.react || !requirements.web_sdk) {
    return "manifest lacks react or web_sdk requirements";
  }
  if (!inRange(reactVersion, requirements.react)) {
    return "react " + reactVersion + " is outside [" + requirements.react.min + ", " + requirements.react.max_exclusive + ")";
  }
  if (!inRange(sdkVersion, requirements.web_sdk)) {
    return "web_sdk " + sdkVersion + " is outside [" + requirements.web_sdk.min + ", " + requirements.web_sdk.max_exclusive + ")";
  }
  return null;
};

// A page loaded with an older SDK is refused instead of being served newer
// rules it does not understand.
window.__fonsRequest = (clientSdk: string) => {
  if (!inRange(clientSdk, { min: "0.1.0", max_exclusive: "0.2.0" })) {
    return { ok: false, code: "UNSUPPORTED_VERSION" };
  }
  return { ok: true, code: "OK" };
};

const sha256Hex = async (text: string): Promise<string> => {
  const bytes = new TextEncoder().encode(text);
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(digest)).map((byte) => byte.toString(16).padStart(2, "0")).join("");
};

const SHARED_MODULES = [
  "shared/react.js",
  "shared/jsx-runtime.js",
  "shared/react-dom.js",
  "shared/react-dom-client.js",
  "shared/web-sdk.js"
];

const verifySharedRuntime = async (integrity: Record<string, string>) => {
  for (const name of SHARED_MODULES) {
    const expected = integrity[name];
    if (!expected) return { ok: false, detail: name + " is not listed" };
    const response = await fetch("/" + name);
    if (!response.ok) return { ok: false, detail: name + " request failed with " + response.status };
    const text = await response.text();
    const actual = "sha256-" + (await sha256Hex(text));
    if (actual !== expected) return { ok: false, detail: name + " digest mismatch" };
  }
  return { ok: true, detail: "ok" };
};

const loadVerifiedPlugin = async (id: string, integrity: Record<string, string> | null) => {
  if (!integrity) throw new Error("integrity manifest unavailable");
  const response = await fetch("/plugins/" + id + ".js");
  if (!response.ok) throw new Error("asset request failed with " + response.status);
  const text = await response.text();
  const expected = integrity[id + ".js"];
  if (!expected) throw new Error("not listed in the integrity manifest");
  const actual = "sha256-" + (await sha256Hex(text));
  if (actual !== expected) throw new Error("integrity mismatch");
  const blobUrl = URL.createObjectURL(new Blob([text], { type: "text/javascript" }));
  try {
    return await import(/* @vite-ignore */ blobUrl);
  } finally {
    URL.revokeObjectURL(blobUrl);
  }
};

function App() {
  const [theme, setTheme] = useState("light");
  const [route, setRoute] = useState(() => window.location.hash.slice(1) || "/");
  const [plugins, setPlugins] = useState<LoadedPlugin[]>([]);
  const [entries, setEntries] = useState<PluginEntry[]>([]);

  useEffect(() => {
    const onHash = () => setRoute(window.location.hash.slice(1) || "/");
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      const loaded: LoadedPlugin[] = [];
      const report: PluginEntry[] = [];
      let integrity: Record<string, string> | null = null;
      try {
        const response = await fetch("/plugins-integrity.json");
        if (response.ok) integrity = await response.json();
      } catch {
        integrity = null;
      }
      const shared = integrity ? await verifySharedRuntime(integrity) : { ok: false, detail: "integrity manifest unavailable" };
      if (!shared.ok) {
        const reason = "shared runtime integrity: " + shared.detail;
        const blocked = PLUGIN_IDS.map((id) => ({ id, loaded: false, reason }));
        if (!cancelled) {
          setPlugins([]);
          setEntries(blocked);
          window.__fonsReport = blocked;
          const status = document.getElementById("status");
          if (status) status.textContent = "ready";
        }
        return;
      }
      for (const id of PLUGIN_IDS) {
        try {
          const mod = await loadVerifiedPlugin(id, integrity);
          const failure = requirementFailure(mod.manifest && mod.manifest.requires, React.version);
          if (failure) {
            report.push({ id: mod.manifest.id, loaded: false, reason: failure });
            continue;
          }
          loaded.push({ id: mod.manifest.id, Component: mod.Component, runtime: mod.runtime });
          report.push({ id: mod.manifest.id, loaded: true, runtime: mod.runtime });
        } catch (error) {
          report.push({ id, loaded: false, reason: "load failed: " + String(error) });
        }
      }
      if (!cancelled) {
        setPlugins(loaded);
        setEntries(report);
        window.__fonsReport = report;
        const status = document.getElementById("status");
        if (status) status.textContent = "ready";
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const themeValue: ThemeValue = {
    theme,
    toggle: () => setTheme((current) => (current === "light" ? "dark" : "light"))
  };
  const routeValue: RouteValue = {
    route,
    navigate: (next: string) => {
      window.location.hash = next;
    }
  };

  return (
    <ThemeContext.Provider value={themeValue}>
      <RouteContext.Provider value={routeValue}>
        <div id="host">
          <button id="toggle" onClick={themeValue.toggle}>toggle</button>
          <span id="theme-value">{theme}</span>
          <span id="route-value">{route}</span>
          <div id="slots">
            {plugins.map((plugin) => (
              <section key={plugin.id} data-plugin={plugin.id}>
                <plugin.Component />
              </section>
            ))}
          </div>
          <pre id="status">loading</pre>
          <pre id="report">{JSON.stringify(entries)}</pre>
        </div>
      </RouteContext.Provider>
    </ThemeContext.Provider>
  );
}

createRoot(document.getElementById("root")!).render(<App />);
