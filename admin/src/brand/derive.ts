// Derives the admin's accent tokens from a brand colour. A line-for-line copy of core/brand/derive.go, tested
// against the vectors that file writes; change both together.

export type TokenSet = Record<string, string>;

export type Tokens = {
  light: TokenSet;
  dark: TokenSet;
  adjustedLight: boolean;
  adjustedDark: boolean;
};

const minContrast = 4.5;

// Backgrounds an accent sits on, as in the admin's token sheet.
const lightBackgrounds = ["#ffffff", "#f6f6f4", "#efefec"];
const darkBackgrounds = ["#101113", "#17181b", "#1e2024"];

// Today's light tokens: the light side when only a dark accent is set, so that saving a dark colour alone
// changes nothing in the light theme.
const defaultLight: TokenSet = {
  accent: "#0a6f78",
  "accent-soft": "#ddefef",
  focus: "#0a6f78",
  "on-accent": "#ffffff",
};

const lightOnAccent = "#ffffff";
const darkOnAccent = "#101113";

// Builds both themes from the brand colours; null when there is nothing to emit.
// A malformed colour counts as not set. A given accentDark is used as it is; passesDark is its refusal rule.
export function derive(accentIn: string, accentDarkIn: string): Tokens | null {
  const accent = normalize(accentIn);
  const accentDark = normalize(accentDarkIn);
  if (accent === "" && accentDark === "") return null;
  let adjustedLight = false;
  let adjustedDark = false;
  let light: TokenSet;
  let lightAccent: string;
  let darkAccent: string;
  if (accent !== "") {
    lightAccent = fit(accent, false);
    adjustedLight = lightAccent !== accent;
    light = lightSet(lightAccent, softOf(accent, false));
  } else {
    lightAccent = defaultLight["accent"]!;
    light = { ...defaultLight };
  }
  // The soft tint takes the hue of the colour the dark accent came from, as fit does.
  let darkStart = accent;
  if (accentDark !== "") {
    darkStart = accentDark;
    darkAccent = accentDark;
  } else {
    darkAccent = fit(accent, true);
    adjustedDark = darkAccent !== accent;
  }
  const dark: TokenSet = {
    accent: darkAccent,
    "accent-soft": softOf(darkStart, true),
    focus: darkAccent,
    "focus-on-ink": lightAccent,
    "on-accent": darkOnAccent,
  };
  light["focus-on-ink"] = darkAccent;
  return { light, dark, adjustedLight, adjustedDark };
}

function lightSet(accent: string, soft: string): TokenSet {
  return { accent, "accent-soft": soft, focus: accent, "on-accent": lightOnAccent };
}

// Whether hex keeps 4.5:1 on every dark background, its own soft tint included.
export function passesDark(hex: string): boolean {
  const h = normalize(hex);
  return h !== "" && passes(h, softOf(h, true), true);
}

// Lower-cases a #rrggbb colour; anything else is "".
function normalize(hex: string): string {
  const h = hex.trim().toLowerCase();
  return parseHex(h) === null ? "" : h;
}

function passes(hex: string, soft: string, dark: boolean): boolean {
  const bgs = dark ? darkBackgrounds : lightBackgrounds;
  for (const bg of [soft, ...bgs]) {
    if (contrastHex(hex, bg) < minContrast) return false;
  }
  return true;
}

// The pale (light) or deep (dark) tint of the start colour's hue that the accent also sits on.
function softOf(start: string, dark: boolean): string {
  const [r, g, b] = parseHex(start)!;
  const [, c, h] = srgbToOKLCH(r, g, b);
  if (dark) return oklchToHex(0.3, Math.min(c, 0.05), h);
  return oklchToHex(0.94, Math.min(c, 0.035), h);
}

// Returns start when it passes on its theme; otherwise the nearest lightness that does, with hue and chroma
// kept as far as the sRGB gamut allows.
function fit(start: string, dark: boolean): string {
  const soft = softOf(start, dark);
  if (passes(start, soft, dark)) return start;
  const [r, g, b] = parseHex(start)!;
  const [l0, c0, h] = srgbToOKLCH(r, g, b);
  const tryL = (l: number) => oklchToHex(l, c0, h);
  // lo always fails the rule and hi always passes (black on light, white on dark); keep that invariant.
  let lo = l0;
  let hi = dark ? 1.0 : 0.0;
  for (let i = 0; i < 40; i++) {
    const mid = (lo + hi) / 2;
    if (passes(tryL(mid), soft, dark)) hi = mid;
    else lo = mid;
  }
  return tryL(hi);
}

// The WCAG contrast ratio of two #rrggbb colours.
function contrastHex(a: string, b: string): number {
  let la = luminance(a);
  let lb = luminance(b);
  if (la < lb) [la, lb] = [lb, la];
  return (la + 0.05) / (lb + 0.05);
}

function luminance(hex: string): number {
  const [r, g, b] = parseHex(hex)!;
  return 0.2126 * toLinear(r) + 0.7152 * toLinear(g) + 0.0722 * toLinear(b);
}

// Reads #rrggbb into 0..1 channels.
function parseHex(hex: string): [number, number, number] | null {
  if (!/^#[0-9a-f]{6}$/i.test(hex)) return null;
  const v = parseInt(hex.slice(1), 16);
  return [((v >> 16) & 0xff) / 255, ((v >> 8) & 0xff) / 255, (v & 0xff) / 255];
}

function toLinear(c: number): number {
  if (c <= 0.04045) return c / 12.92;
  return Math.pow((c + 0.055) / 1.055, 2.4);
}

function fromLinear(c: number): number {
  if (c <= 0.0031308) return c * 12.92;
  return 1.055 * Math.pow(c, 1 / 2.4) - 0.055;
}

// Converts sRGB channels (0..1) to OKLCH, hue in degrees.
function srgbToOKLCH(r0: number, g0: number, b0: number): [number, number, number] {
  const r = toLinear(r0);
  const g = toLinear(g0);
  const b = toLinear(b0);
  const lc = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const mc = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const sc = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  const l = 0.2104542553 * lc + 0.793617785 * mc - 0.0040720468 * sc;
  const a = 1.9779984951 * lc - 2.428592205 * mc + 0.4505937099 * sc;
  const bb = 0.0259040371 * lc + 0.7827717662 * mc - 0.808675766 * sc;
  const c = Math.hypot(a, bb);
  if (c < 1e-4) {
    // A pure grey has no hue; float noise must not invent one.
    return [l, 0, 0];
  }
  let h = (Math.atan2(bb, a) * 180) / Math.PI;
  if (h < 0) h += 360;
  return [l, c, h];
}

// The linear sRGB of an OKLCH colour, not clamped.
function oklchToLinear(l: number, c: number, h: number): [number, number, number] {
  const a = c * Math.cos((h * Math.PI) / 180);
  const bb = c * Math.sin((h * Math.PI) / 180);
  let lc = l + 0.3963377774 * a + 0.2158037573 * bb;
  let mc = l - 0.1055613458 * a - 0.0638541728 * bb;
  let sc = l - 0.0894841775 * a - 1.291485548 * bb;
  lc = lc * lc * lc;
  mc = mc * mc * mc;
  sc = sc * sc * sc;
  return [
    4.0767416621 * lc - 3.3077115913 * mc + 0.2309699292 * sc,
    -1.2684380046 * lc + 2.6097574011 * mc - 0.3413193965 * sc,
    -0.0041960863 * lc - 0.7034186147 * mc + 1.707614701 * sc,
  ];
}

function inGamut(r: number, g: number, b: number): boolean {
  const eps = 1e-6;
  return r >= -eps && r <= 1 + eps && g >= -eps && g <= 1 + eps && b >= -eps && b <= 1 + eps;
}

// Clips chroma until the colour fits the sRGB gamut (hue and lightness kept), then rounds to #rrggbb.
function oklchToHex(l0: number, c: number, h: number): string {
  const l = Math.max(0, Math.min(1, l0));
  let [r, g, b] = oklchToLinear(l, c, h);
  if (!inGamut(r, g, b)) {
    let lo = 0.0;
    let hi = c;
    for (let i = 0; i < 40; i++) {
      const mid = (lo + hi) / 2;
      const [mr, mg, mb] = oklchToLinear(l, mid, h);
      if (inGamut(mr, mg, mb)) lo = mid;
      else hi = mid;
    }
    [r, g, b] = oklchToLinear(l, lo, h);
  }
  return "#" + [r, g, b].map((v) => to8(v).toString(16).padStart(2, "0")).join("");
}

// Clamped to 0..1 first, so Math.round (half up) agrees with Go's half away from zero.
function to8(linear: number): number {
  const v = Math.round(fromLinear(Math.max(0, Math.min(1, linear))) * 255);
  return Math.max(0, Math.min(255, v));
}
