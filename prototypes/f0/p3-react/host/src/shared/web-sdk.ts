import React from "react";

export type ThemeValue = {
  theme: string;
  toggle: () => void;
};

export type RouteValue = {
  route: string;
  navigate: (next: string) => void;
};

export const ThemeContext = React.createContext<ThemeValue>({
  theme: "light",
  toggle: () => {}
});

export const RouteContext = React.createContext<RouteValue>({
  route: "/",
  navigate: () => {}
});

export const sdkVersion = "0.1.0";
