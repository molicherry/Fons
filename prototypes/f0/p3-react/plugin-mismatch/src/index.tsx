import React, { useContext, useState } from "react";
import { ThemeContext, sdkVersion } from "@fons/web";

export const manifest = { id: "plugin-mismatch", peerReact: "^18.0.0", sdk: "^0.1.0" };

export const runtime = {
  reactIsHostReact: React === (window as any).__fonsReact,
  themeIsHostContext: ThemeContext === (window as any).__fonsTheme,
  sdkVersion
};

export function Component() {
  const theme = useContext(ThemeContext);
  const [count, setCount] = useState(0);
  return (
    <div className="plugin" data-plugin-id="plugin-mismatch">
      <span className="plugin-theme">{theme.theme}</span>
      <button className="plugin-count" onClick={() => setCount((current) => current + 1)}>
        count:{count}
      </button>
    </div>
  );
}
