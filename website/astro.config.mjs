import { defineConfig } from "astro/config";

export default defineConfig({
  // GitHub Pages serves a project site under the name of the repository.
  site: "https://geovannewashington.github.io",
  base: "/ytwatch",

  // The default also drops the space between a word and a tag on the next line.
  compressHTML: true,

  vite: {
    // The screenshots live in ../docs/assets, shared with the README.
    server: { fs: { allow: [".."] } },
  },
});
