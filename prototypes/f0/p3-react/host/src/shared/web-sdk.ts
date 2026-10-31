import React from "react";

export type ThemeValue = {
  theme: string;
  toggle: () => void;
};

// The SDK entry imports React the same way the react entry does, so the shared
// build emits one React module reused by host and plugins.
export const ThemeContext = React.createContext<ThemeValue>({
  theme: "light",
  toggle: () => {}
});

export const sdkVersion = "0.1.0-f0";
