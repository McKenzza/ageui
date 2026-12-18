PDFKit 0.21.0 (MIT), browser distribution bundled locally using esbuild 0.28.2.

    esbuild node_modules/pdfkit/js/pdfkit.standalone.js --external:url --bundle --platform=browser --format=esm --minify --outfile=pdfkit.js

The browser never executes the Node-only url fallback. No runtime npm or CDN access is required.
DejaVu Sans regular and bold come from fonts-dejavu-core (see DejaVu-LICENSE).
The hi.woff and zh.woff files are the 400 normal Devanagari and Chinese Simplified WOFF subsets
from @fontsource/noto-sans-devanagari and @fontsource/noto-sans-sc 5.3.2 (SIL OFL).
