import { element, percent, swatch } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { isLockfile, languageColor, languageOf, useLanguages } from './viewer-languages.js?v=8dda1cfa0ff464e93be30ce8df8dcaeb8db1bce0c7f96d4eab499290a7bc112c';
import { ringCanvas, ringWedges } from './viewer-license-ring.js?v=13e7ea379a29b8163d07285d60ad9d7d36bfe145b66ff8c34959ef512b647199';
/**
 * The code lines of every analysed file by its language, largest first. Lockfiles and files no plugin read carry no
 * code lines of their own, so they stay out: the ring is the code, not the tree.
 */
export function codeByLanguage(files) {
    const totals = new Map();
    for (const entry of files) {
        const lines = entry.quality?.codeLines ?? 0;
        if (entry.analysed === false || isLockfile(entry.path) || lines <= 0)
            continue;
        const name = languageOf(entry);
        totals.set(name, (totals.get(name) ?? 0) + lines);
    }
    return [...totals].sort((left, right) => right[1] - left[1] || left[0].localeCompare(right[0]));
}
/** A share as the legend says it: a language too small to round to a tenth still reads as present. */
function share(ratio) {
    return ratio > 0 && ratio < .001 ? '<0.1%' : percent(ratio);
}
/** The ring and its legend; without code lines, the frame alone. */
export function languageRing(details) {
    const panel = element('section', 'fx-sunburst fx-sunburst-compact license-map');
    // The names and colours come with the inspection's own language list, which file pages load on their own.
    useLanguages(details.metrics);
    const shares = codeByLanguage(details.metrics.files);
    const total = shares.reduce((sum, [, lines]) => sum + lines, 0);
    const svg = ringCanvas();
    const legend = element('div', 'fx-map-summary deps-ring-legend');
    panel.append(element('div', 'fx-map-heading'), svg, legend);
    svg.append(...ringWedges(shares.map(([name, lines]) => ({ amount: lines, band: '', fill: languageColor(name), title: `${name} · ${share(lines / total)}` }))));
    if (!total) {
        panel.setAttribute('aria-label', 'No code lines in this inspection.');
        return panel;
    }
    const line = element('div');
    for (const [name, lines] of shares) {
        const item = element('span');
        item.append(swatch('license-swatch', languageColor(name)), name, element('span', 'deps-quiet', share(lines / total)));
        line.append(item);
    }
    legend.append(line);
    panel.setAttribute('aria-label', `Code lines by language: ${shares.map(([name, lines]) => `${name} ${share(lines / total)}`).join(', ')}.`);
    return panel;
}
