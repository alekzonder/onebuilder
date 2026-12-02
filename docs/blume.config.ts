import { defineConfig } from "blume";

// Every .md page under docs/ is part of the site, except internal material.
// Pages link to each other by site route ([configuration](/configuration)),
// never by .md path: see "Documentation site" in docs/development.md.
export default defineConfig({
  title: "onebuilder",
  description:
    "Builds artifacts from a git repository when what they are made of changed: YAML builds, cron, versions kept in the artifact, notifications through onenotify.",
  logo: { image: { light: "/favicon.svg", alt: "onebuilder" } },
  deployment: {
    base: "/onebuilder",
    site: "https://alekzonder.github.io",
  },
  github: {
    owner: "alekzonder",
    repo: "onebuilder",
    dir: "docs",
  },
  content: {
    root: ".",
    exclude: ["superpowers/**", "node_modules/**", "dist/**", "**/_*", "**/.*"],
  },
  navigation: {
    sidebar: {
      display: "group",
    },
  },
});
