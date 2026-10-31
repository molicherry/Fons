import React, { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { ThemeContext, type ThemeValue } from "@fons/web";

type PluginRuntime = {
  reactIsHostReact: boolean;
  themeIsHostContext: boolean;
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
    __fonsReport: PluginEntry[];
  }
}

window.__fonsReact = React;
window.__fonsTheme = ThemeContext;

const PLUGIN_IDS = ["plugin-a", "plugin-b", "plugin-mismatch"];

function App() {
  const [theme, setTheme] = useState("light");
  const [plugins, setPlugins] = useState<LoadedPlugin[]>([]);
  const [entries, setEntries] = useState<PluginEntry[]>([]);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      const loaded: LoadedPlugin[] = [];
      const report: PluginEntry[] = [];
      const hostMajor = React.version.split(".")[0];
      for (const id of PLUGIN_IDS) {
        const mod = await import("/plugins/" + id + ".js");
        const peerMajor = (String(mod.manifest.peerReact).match(/[0-9]+/) || [""])[0];
        if (peerMajor !== hostMajor) {
          report.push({
            id: mod.manifest.id,
            loaded: false,
            reason:
              "peer react " + mod.manifest.peerReact + " is incompatible with host " + React.version
          });
          continue;
        }
        loaded.push({ id: mod.manifest.id, Component: mod.Component, runtime: mod.runtime });
        report.push({ id: mod.manifest.id, loaded: true, runtime: mod.runtime });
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

  const value: ThemeValue = {
    theme,
    toggle: () => setTheme((current) => (current === "light" ? "dark" : "light"))
  };

  return (
    <ThemeContext.Provider value={value}>
      <div id="host">
        <button id="toggle" onClick={value.toggle}>
          toggle
        </button>
        <span id="theme-value">{theme}</span>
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
    </ThemeContext.Provider>
  );
}

createRoot(document.getElementById("root")!).render(<App />);
