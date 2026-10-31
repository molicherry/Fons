import React, { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { RouteContext, ThemeContext, sdkVersion, type RouteValue, type ThemeValue } from "@fons/web";

type Range = { min: string; max_exclusive: string };

type Requirements = {
  react?: Range;
  web_sdk?: Range;
};

type PluginRuntime = {
  reactIsHostReact: boolean;
  themeIsHostContext: boolean;
  routeIsHostContext: boolean;
  sdkVersion: string;
};

type LoadedPlugin = {
  id: string;
  Component: React.ComponentType;
  runtime: PluginRuntime;
};

type PluginEntry = {
  id: string;
  loaded: boolean;
  runtime?: PluginRuntime;
  reason?: string;
};

declare global {
  interface Window {
    __fonsReact: typeof React;
    __fonsTheme: typeof ThemeContext;
    __fonsRoute: typeof RouteContext;
    __fonsSdk: string;
    __fonsReport: PluginEntry[];
  }
}

window.__fonsReact = React;
window.__fonsTheme = ThemeContext;
window.__fonsRoute = RouteContext;
window.__fonsSdk = sdkVersion;

// plugin-missing is intentionally not built: its import must fail without
// stopping the other plugins from mounting.
const PLUGIN_IDS = ["plugin-a", "plugin-b", "plugin-mismatch", "plugin-future", "plugin-missing"];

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
      for (const id of PLUGIN_IDS) {
        try {
          const mod = await import("/plugins/" + id + ".js");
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
