---
name: "Gridhelm portal"
description: "A technical specification index for model operations."
colors:
  accent: "#2455d6"
  accent-soft: "#edf2ff"
  accent-hover: "#1947bc"
  rail: "#f8fafc"
  rail-active: "#e6efff"
  canvas: "#f7f8fa"
  surface: "#fff"
  ink: "#222a36"
  muted: "#606b7a"
  line: "#e0e4eb"
  control-border: "#7d899c"
  positive: "#26734f"
  positive-soft: "#eaf5ee"
  transition: "#825a14"
  transition-soft: "#fff4de"
  idle: "#526582"
  idle-soft: "#edf1f9"
  danger: "#a23434"
  danger-border: "#d9b7b7"
  focus: "#3d6fe1"
typography:
  display:
    fontFamily: "Barlow, sans-serif"
    fontSize: "clamp(28px, 3vw, 36px)"
    fontWeight: 600
    lineHeight: 1.2
    letterSpacing: "-0.025em"
  headline:
    fontFamily: "Barlow, sans-serif"
    fontSize: "23px"
    fontWeight: 600
    lineHeight: 1.25
    letterSpacing: "-0.015em"
  title:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif"
    fontSize: "15px"
    fontWeight: 650
    lineHeight: 1.5
    letterSpacing: "-0.01em"
  body:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.5
  label:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif"
    fontSize: "13px"
    fontWeight: 550
    lineHeight: 1.5
  code:
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace"
    fontSize: "12px"
    fontWeight: 400
    lineHeight: 1.5
rounded:
  control: "7px"
  panel: "12px"
  chip: "5px"
  feedback: "8px"
spacing:
  "4": "4px"
  "8": "8px"
  "12": "12px"
  "16": "16px"
  "20": "20px"
  "24": "24px"
  "28": "28px"
  "32": "32px"
  "40": "40px"
  "48": "48px"
components:
  button-primary:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.surface}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  button-primary-hover:
    backgroundColor: "{colors.accent-hover}"
  button-secondary:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  button-danger:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.danger}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "9px 12px"
  navigation-active:
    backgroundColor: "{colors.rail-active}"
    textColor: "{colors.surface}"
    rounded: "{rounded.control}"
    padding: "12px"
  status-ready:
    backgroundColor: "{colors.positive-soft}"
    textColor: "{colors.positive}"
    rounded: "{rounded.chip}"
    padding: "3px 9px"
  card:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.panel}"
    padding: "20px"
  memory-meter:
    backgroundColor: "#e1e8f7"
    height: "6px"
    rounded: "3px"
---

# Gridhelm portal design system

The planned Catalog view uses filterable cards and a detail panel. Model files use a worker-specific table with transfer and verification state. Keep keyboard focus and filters when returning from either detail view. [Portal delivery](../tasks/plan.md)

## Overview

The five serving and administration views are the qualified M4 baseline. During M5, keep dataset and training actions out of navigation until the corresponding project-scoped APIs are available.

Gridhelm uses a light navigation rail, a fleet comparison table and a detail view for the selected worker. Magic UI supplies the adapted capacity gauge and gradient wordmark. Dot Pattern marks the sign-in panel and Blur Fade introduces workspace views. Radix Themes supplies interactive controls and the table. Barlow Semibold titles, platform-sans labels and tabular figures distinguish resource names from measurements.

The portal adapts the free Magic UI components to local CSS tokens. The memory gauge exposes its measured percentage to assistive technology. Fleet and integration cards use pointer highlights on devices with hover support. Reduced-motion preferences disable transitions. [Circular progress](https://magicui.design/docs/components/animated-circular-progress-bar) · [Magic Card](https://magicui.design/docs/components/magic-card) · [Gradient text](https://magicui.design/docs/components/animated-gradient-text) · [Dot Pattern](https://magicui.design/docs/components/dot-pattern) · [Blur Fade](https://magicui.design/docs/components/blur-fade) · [License](src/magicui/LICENSE.txt)

GPUStack’s worker inventory informed the comparison table. Its deployment flow informed the explicit placement action. The playground puts connection settings beside the prompt and streamed response on desktop.

**Key Characteristics**

- Light navigation with a near-white working canvas.
- Barlow Semibold titles, platform-sans controls and tabular data numerals.
- Bordered resource panels, compact data rows and explicit textual states.
- Wrapping navigation and stacked forms on narrow screens.

## Colors

The palette combines slate, near-white surfaces and cobalt, with semantic status fills. The frontmatter records source values.

### Primary

- **Cobalt** identifies primary actions, links, focused data and serving-chart lines. Its pale companion marks placement previews.
- **Focus cobalt** forms a three-pixel outline with a three-pixel offset on keyboard-focusable controls.

### Neutral

- **Pale slate** anchors the navigation rail. Blue marks the selected destination.
- **Near-white canvas** supports white working panels.
- **Ink** carries data and headings. **Muted slate** carries supporting copy and freshness labels.
- **Divider gray** separates panels and data rows. **Control slate** outlines native fields and secondary buttons.

### Status

- **Ready green** and its soft fill identify ready deployments and verified integrations.
- **Transition amber** and its soft fill identify starting, draining and stopping.
- **Idle slate-blue** identifies an idle deployment with a retained reservation.
- **Destructive red** labels stop actions. Inline confirmation uses a pale red panel, and request errors use an amber alert panel.

**The State Text Rule.** Pair state color with visible text so readiness, transitions and unavailable samples remain explicit.

## Typography

Barlow Semibold is the title face with a sans-serif fallback. The body and controls use the platform sans-serif stack. Code and endpoint text use the platform monospace stack. The self-hosted title face is declared at weight 600 with font synthesis disabled. Its included [SIL Open Font License](src/assets/OFL.txt) accompanies [the font asset](src/assets/Barlow-SemiBold.ttf).

### Hierarchy

- **Display** is the responsive page heading. The sign-in panel uses a 28px title.
- **Headline** identifies the selected resource. The narrow node heading reduces to 22px.
- **Title** identifies resource panels in platform sans. Compact fourth-level headings use 13px.
- **Body** establishes a 14px root with a 1.5 line height. Supporting descriptions commonly use 12–13px, with paragraphs bounded to 74ch.
- **Label** identifies form fields. Supporting notes use 10–12px according to context.
- **Code** carries identifiers, endpoints and API schema paths. Preformatted output increases line height to 1.6 and wraps long content.

Numerical resource values and data tables use tabular figures. Memory availability uses a prominent 27px value, while the fleet summary uses 20px values, reduced to 17px on narrow screens.

**The Title Hierarchy Rule.** Use Barlow Semibold for page and resource titles, with platform sans for compact section headings, controls and data.

## Layout

The desktop shell places a light navigation rail beside the active workspace. Fleet totals lead into a searchable Radix Themes table comparing worker status, available RAM, GPUs and cache space. Selecting a worker updates the resource panels below it. New deployment opens the placement form for that worker. Viewers can open a preview.

At narrow widths, navigation wraps above the workspace, detail panels stack, and the worker table scrolls horizontally inside its container.

The selected node and active view remain in the URL. The desktop navigation exposes Nodes & deployments, Projects & keys, Playground, Integrations and API explorer. [The application shell](src/main.tsx) owns these view transitions.

## Elevation & Depth

Working panels use white fills, thin borders and small tonal changes. Placement previews, confirmations and secret panels distinguish context through pale fills. The inspected stylesheet defines a flat hierarchy with border and color state changes. The one view-entry reveal lasts 180ms and uses a short clip-path transition. Button background and border changes last 120ms. Reduced-motion preferences disable animations and transitions.

**The Surface Boundary Rule.** Use thin borders and tonal fills to separate working areas and preserve the flat resource-panel hierarchy.

## Shapes

Panels use gently rounded corners from the panel radius. Buttons, links styled as buttons, native inputs and navigation selections share the control radius. Status pills use the smaller chip radius. Alerts, confirmations and code blocks use the feedback radius. One-pixel borders carry container boundaries. Status dots and identity avatars are circular.

## Components

### Buttons

Primary actions use a solid cobalt fill and white text. Secondary actions use a white fill with a slate border. Destructive actions retain the same control shape with red text and a pale red border. Standard buttons have a minimum height of 38px and compact padding. Hover changes fill and border over 120ms. Disabled buttons lower opacity to 0.55 and keep their label. Keyboard focus uses the shared cobalt outline.

### Inputs / Fields

Native inputs, selects and textareas use white fills, the control border, the shared control radius, a minimum height of 40px and 9px by 12px padding. Visible labels sit above the control with a six-pixel gap. Placeholder text uses muted slate. Textareas resize vertically from a minimum height of 136px. Supporting field notes use normal-weight text. Errors appear in visible alert panels.

### Navigation

The rail pairs icons with text. A blue selection and `aria-current` identify the active destination. The skip link becomes visible on keyboard focus.

### Chips

Status pills are compact, semibold and text-bearing. Ready and verified use green, transitional lifecycle states use amber, idle uses slate-blue, and other states retain neutral styling. These pills present status text.

### Cards / Containers

Resource cards use the white surface, one-pixel divider border, panel radius and 20px padding. Workspace sections increase padding to 28px on desktop. Narrow layouts use 20px vertical and 16px horizontal padding. Data is arranged in aligned label-value pairs with wrapping identifiers.

### Deployment inspection

The named deployment stays visible as a bordered section within the resource context. The current state, identity, loading policy and operation history sit with its controls. Placement preview uses a pale cobalt panel before creation. Stop confirmation names both the deployment and its node in an inline pale red panel. [Deployment operations](src/Operations.tsx) implement these states.

### Resource readings

Memory availability pairs an animated circular gauge with exact capacity readings. Time-series charts use cobalt lines, a 150px plotting area and gaps for missing samples. Freshness text remains adjacent to the resource it describes. [Serving metrics](src/Serving.tsx) retain timestamped sample readings alongside [the chart](src/MetricChart.tsx).

## Do's and Don'ts

### Do

- Do keep readiness, freshness, loading and unavailable values explicit in text.
- Do use tabular numerals for resource readings and aligned definition lists.
- Do preserve visible labels, cobalt focus outlines and the skip link.
- Do stack forms and keep wide tables in their scrolling container at narrow widths.
- Do honor reduced-motion preferences and self-host the licensed title font.

### Don't

- Don't communicate lifecycle state through color alone.
- Don't remove the named deployment and node from the stop confirmation.
- Don't let long identifiers or endpoint strings force the page wider than its viewport.
