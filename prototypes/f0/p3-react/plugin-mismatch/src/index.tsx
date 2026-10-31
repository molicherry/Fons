import React, { useContext, useState } from "react";
import { RouteContext, ThemeContext, sdkVersion } from "@fons/web";

export const manifest = {
  id: "plugin-mismatch",
  requires: {
    react: { min: "18.0.0", max_exclusive: "19.0.0" },
    web_sdk: { min: "0.1.0", max_exclusive: "0.2.0" }
  }
};

export const runtime = {
  reactIsHostReact: React === (window as any).__fonsReact,
  themeIsHostContext: ThemeContext === (window as any).__fonsTheme,
  routeIsHostContext: RouteContext === (window as any).__fonsRoute,
  sdkVersion
};

export function Component() {
  const theme = useContext(ThemeContext);
  const route = useContext(RouteContext);
  const [count, setCount] = useState(0);
  return (
    <div className="plugin" data-plugin-id="plugin-mismatch">
      <span className="plugin-theme">{theme.theme}</span>
      <span className="plugin-route">{route.route}</span>
      <button className="plugin-count" onClick={() => setCount((current) => current + 1)}>
        count:{count}
      </button>
      <button className="plugin-nav" onClick={() => route.navigate("/detail")}>go-detail</button>
    </div>
  );
}
