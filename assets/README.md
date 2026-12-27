# DiffOtter logo kit

The mark is the approved river otter holding an amber diff patch. Use **DiffOtter** in text and `diffotter` for the CLI or project slug.

![DiffOtter logo kit overview](diffotter-kit.png)

## Choose a logo

| Surface | Color artwork | Dark-surface artwork |
| --- | --- | --- |
| Headers, docs, slides | [Horizontal SVG](diffotter-logo.svg) | [Horizontal SVG](diffotter-logo-dark.svg) |
| Portrait or centered layouts | [Stacked SVG](diffotter-logo-stacked.svg) | [Stacked SVG](diffotter-logo-stacked-dark.svg) |
| Avatar or square placement | [Otter SVG](diffotter-mark.svg) | [Otter SVG](diffotter-mark-dark.svg) |
| Space for the name alone | [Wordmark SVG](diffotter-wordmark.svg) | [Wordmark SVG](diffotter-wordmark-dark.svg) |
| One-color printing or signage | [Black logo SVG](monochrome/diffotter-logo-black.svg) | [White logo SVG](monochrome/diffotter-logo-white.svg) |

Every layout has a matching transparent PNG. The horizontal lockups and wordmarks export at 1,200 px wide, stacked lockups at 1,024 px wide, and marks at 512 px square. The `monochrome/` folder also includes the mark, stacked, and wordmark variants in true black and white. For print, use the [color vector PDF](diffotter-logo.pdf), [black vector PDF](monochrome/diffotter-logo-black.pdf), or [white vector PDF](monochrome/diffotter-logo-white.pdf). Print PDFs contain RGB vectors. Use white artwork on a dark surface.

Use SVG for scalable artwork, PNG for systems that accept bitmaps, and the [padded app icon](web/icon-512.png) for avatars displayed against variable backgrounds. For a meaningful logo image, use the text alternative **DiffOtter**. Use an empty alternative when the same name is already supplied by adjacent text.

## Color and placement

| Color | Hex | Role |
| --- | --- | --- |
| River Ink | `#171914` | Light-mode otter and wordmark, dark icon tile, diff signs |
| Patch Amber | `#FFB24E` | The diff patch in both themes |
| Ivory | `#FCFAF1` | Otter and wordmark for dark surfaces |
| Paper | `#F8F6EF` | Light favicon tile and presentation background |

The Geist wordmark is outlined in the delivered SVGs. It needs no font installation. Keep the approved proportions, color pairings, and spacing when placing the logo. [Geist](https://github.com/vercel/geist-font)

Leave clear space around the visible artwork equal to half the height of the amber patch. That is about 12 units when the square mark spans 128 units. Use the horizontal lockup at 160 px wide or more, the stacked lockup at 128 px wide or more, and the standalone mark at 32 px square or more. At smaller sizes, use the dedicated favicon artwork. At 16 px the silhouette and amber patch carry recognition. The whiskers and diff symbols are easier to distinguish at 32 px.


## Review hero artwork

The GitHub review body can show one small, operator-hosted hero illustration: the approved otter mark and an amber diff patch on a river branch. The scene follows the review state. It carries no text, repository data, or tracking parameter, and every review still reads completely with images disabled.

| Surface | Source vector | Optimized asset (720x160, 2x for 360px display) |
| --- | --- | --- |
| Clean, light | [SVG](review/diffotter-review-hero-light.svg) | [review-hero-light.png](review/review-hero-light.png) |
| Clean, dark | [SVG](review/diffotter-review-hero-dark.svg) | [review-hero-dark.png](review/review-hero-dark.png) |
| Open findings, light | [SVG](review/diffotter-review-hero-attention-light.svg) | [review-hero-attention-light.png](review/review-hero-attention-light.png) |
| Open findings, dark | [SVG](review/diffotter-review-hero-attention-dark.svg) | [review-hero-attention-dark.png](review/review-hero-attention-dark.png) |
| Partial or incomplete, light | [SVG](review/diffotter-review-hero-incomplete-light.svg) | [review-hero-incomplete-light.png](review/review-hero-incomplete-light.png) |
| Partial or incomplete, dark | [SVG](review/diffotter-review-hero-incomplete-dark.svg) | [review-hero-incomplete-dark.png](review/review-hero-incomplete-dark.png) |

The PNGs are palette-optimized, under 24 KiB each, and named exactly as the renderer expects. The renderer emits one `<picture>` with a dark `<source>` and a light `<img>` at `alt=""` and `width="360"`, so GitHub picks the matching theme and the image stays useful at a 360px comment width.

### Review charts

[review/charts](review/charts/) holds the pieces for the functional charts: a water gauge for merge risk, river stones for coverage, round number charts for the scorecard, ribbon segments for "the current", severity marks, and optional label frames (`label-*.svg`). They reuse the approved mark, River Ink, Ivory and Patch Amber. Panels come in light and dark; round charts, segments and marks use one version that reads on both. See [Optional charts](../docs/GITHUB.md#optional-charts) for what each one means.

### Enable the hero on a self-hosted instance

1. Copy all six `review-hero-*.png` files and the `charts/` folder to a public static directory you control, for example `https://static.example.com/diffotter/review/`. Use HTTPS except on loopback. Do not add query strings, tokens, per-pull-request paths, external badge services, or tracking pixels.
2. Set the operator-managed policy `output.appearance.heroImageBaseUrl` to that directory without a trailing slash requirement:

```json
{
  "schemaVersion": 1,
  "output": {
    "appearance": {
      "heroImageBaseUrl": "https://static.example.com/diffotter/review"
    }
  }
}
```

Use it in an operator policy file (`diffotter worker --policy <path>`), a workspace policy override, or the `policyJson` sent to publish preview/publish. Leave it unset for text-only reviews. The URL must be a bounded http(s) base without credentials, query string, fragment, whitespace, or dot segments; plain HTTP is accepted only for loopback. The renderer appends only the six fixed filenames above and fixed names under `charts/`, never repository or pull request data. The host must serve `.svg` as `image/svg+xml`. If you publish only the hero files, set `charts` to `false` next to the URL and leave `labels` off. The [Review look](../docs/GITHUB.md#review-looks) page does all of this without JSON. An invalid value fails policy validation; an unsafe value constructed directly fails closed to no image.
3. Republish or preview the review. Preview and live publication share the exact same renderer bytes. DiffOtter itself never fetches the image and has no default outbound connection; GitHub's renderer requests the public asset when a person views the comment. Turning images off in the client leaves the text-first Markdown, tables, and native `details` intact.

For the exact GitHub output and preview contract see [GitHub review presentation](../docs/GITHUB.md#review-presentation-and-preview-contract); for the external dependency entry see [Operations](../docs/OPERATIONS.md#external-dependencies-and-offline-requirements). A self-contained local preview page (`index.html`) with one-click-fix, clean, actionable, partial, and large examples and controls for theme and artwork can be generated with:

```sh
node scripts/review_gallery.mjs internal/publish/testdata/goldens "$HOME/.cache/diffotter-work/review-gallery"
```

## Browser and app icons

| File | Use |
| --- | --- |
| [favicon.svg](web/favicon.svg) | Theme-aware browser icon with a filled tile that stays legible if automatic switching is unavailable |
| [favicon-light.svg](web/favicon-light.svg) and [favicon-dark.svg](web/favicon-dark.svg) | Fixed-theme variants for manual selection |
| [favicon.ico](web/favicon.ico) | Fallback with 16, 32, and 48 px frames |
| [16 px](web/favicon-16.png), [32 px](web/favicon-32.png), [48 px](web/favicon-48.png) | Individual dark-tile PNGs |
| [apple-touch-icon.png](web/apple-touch-icon.png) | 180 px opaque Apple home-screen icon |
| [Safari pinned tab](web/safari-pinned-tab.svg) | Single-color Safari mask artwork |
| [app-icon.svg](web/app-icon.svg) | Rounded tile artwork for avatars and app lists |
| [192 px](web/icon-192.png), [512 px](web/icon-512.png), [maskable 512 px](web/maskable-512.png) | Opaque web app icons and a mask-safe export |
| [site.webmanifest](web/site.webmanifest) | Icon manifest starter with paths relative to the manifest |

Copy the contents of `web/` to a public folder and add the following to the page head. This example uses `/brand/`. The ICO is a fixed dark tile, and the adaptive SVG follows the system color scheme where supported. [MDN icon links](https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Attributes/rel#icon), [Apple web clip icons](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/SafariWebContent/ConfiguringWebApplications/ConfiguringWebApplications.html)

```html
<link rel="icon" href="/brand/favicon.ico" sizes="16x16 32x32 48x48">
<link rel="icon" href="/brand/favicon.svg" type="image/svg+xml" sizes="any">
<link rel="apple-touch-icon" href="/brand/apple-touch-icon.png" sizes="180x180">
<link rel="mask-icon" href="/brand/safari-pinned-tab.svg" color="#171914">
<link rel="manifest" href="/brand/site.webmanifest">
```

Set `start_url` and `scope` in the manifest to suit your app when using installable web app metadata. Keep the PNGs beside the manifest, or update the relative paths together. The maskable art fits inside the manifest safe area. [Web Application Manifest](https://www.w3.org/TR/appmanifest/#icon-masks), [Apple pinned tab masks](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/SafariWebContent/pinnedTabs/pinnedTabs.html)

These assets are available for the source docs and future interface. See [Product](../docs/PRODUCT.md#visual-clarity-requirements) for interaction and accessibility requirements.
