import { renderSunburst } from './viewer-code-map.js?v=c869658db4c866be91e72ddb5abc97db492212c8ce8fdde47117e7d0a3c9168d';
import { choice, pager } from './viewer-controls.js?v=058a7be7e7b5b397b8cca467b6767fde54971da4e7a3cbc8d2cc7c04932b7042';
import { basename, collator, count, element, inside, link, parentPath } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { fileHref, hotspotScore, scorePeak } from './viewer-file-figures.js?v=5422552e324ca9259c946f825ee109dcd7b8b3cad7327f7c0f8ec014069221eb';
import { localValue, measured } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
import { breadcrumbs, liftToTitle } from './viewer-layout.js?v=a52ee0f5e96a8b61d0286adf5484fb11b782fba4a03136eec43d2f83b0f6948c';
import { band, bandLimits, rankTitle } from './viewer-map-scale.js?v=9bc13dc3ced14bdfe05bc5ac9a52c63e05e797c4885efc44162cbd95054d4e5a';
import { bandScale, compareValues, firstSortAscending } from './viewer-metric-format.js?v=dcbe32262f1433d733b28cc908ce6b99b5ec59a5cb7d6222108e793d9f8da35e';
import { labelOf, pluginMetrics, pluginSpec } from './viewer-metrics.js?v=ca4297acac048174add2c1c460ef459c8c1fb38b593e8a9918d5254868fb959d';
const maxRanked = 10;
const hotspotChoices = [
    ['complexity', labelOf('complexity')],
    ['cognitive', labelOf('cognitive')],
    ['missedLines', 'Uncovered lines'],
    ['duplication', 'Duplicated lines'],
    ['churn', 'Git churn'],
];
/**
 * What Hotspots ranks by: Repometry's rankings, then every other plugin's metric this inspection ran that has a worse
 * end to rank by. The window is part of what churn means, so it is in the metric's name rather than in a sentence.
 */
function rankChoices(days) {
    return [
        ...hotspotChoices.map(([value, name]) => [value, value === 'churn' && days ? `Changes in ${count(days)} days` : name]),
        ...pluginMetrics().filter(spec => spec.hotspot && measured(spec.descriptor)).map(spec => [spec.key, spec.label]),
    ];
}
/** What makes the churn count incomplete, when anything does: missing history, a shallow checkout, a capped scan. */
function churnCaveat(window) {
    if (!window)
        return 'Git history is unavailable for this inspection.';
    return [window.shallow ? 'The checkout is shallow, so older changes are missing.' : '',
        window.capReached ? `Only the latest ${count(window.maxCommits)} commits were scanned.` : ''].filter(Boolean).join(' ');
}
/**
 * Files by another plugin's metric, worst first. Where lower is better a zero is nothing to fix and stays off the list,
 * as with Repometry's own rankings; where higher is better every measured file ranks.
 */
function pluginRanking(files, spec) {
    const order = compareValues(firstSortAscending(spec));
    const ranks = (value) => value !== null && (spec.descriptor.better === 'higher' || value > 0);
    return files.flatMap(entry => {
        const value = localValue(entry, spec);
        return ranks(value) ? [{ entry, value }] : [];
    }).sort((a, b) => order(a.value, b.value) || collator.compare(a.entry.path, b.entry.path)).map(({ entry }) => entry);
}
function ranked(details, files, metric) {
    const plugin = pluginSpec(metric);
    if (plugin)
        return pluginRanking(files, plugin);
    const byPath = new Map(files.map(entry => [entry.path, entry]));
    return (details.metrics.hotspots[metric] ?? []).flatMap(path => byPath.get(path) ?? []);
}
function rankRow(entry, metric, navigation, peak, limits) {
    const row = element('li');
    const title = link(fileHref(navigation, entry.path), basename(entry.path), 'fx-rank-link');
    title.append(element('span', 'fx-rank-path', parentPath(entry.path) || '/'));
    const value = hotspotScore(entry, metric);
    const mark = element('span', 'fx-rank-mark');
    // An unmeasured file has no bar and no band: a zero-length bar would read as a measured zero.
    mark.style.setProperty('--length', `${(value ?? 0) / peak * 100}%`);
    if (value !== null)
        mark.dataset.band = String(band(entry, metric, value, peak, limits));
    mark.setAttribute('aria-hidden', 'true');
    row.append(title, mark, element('strong', 'fx-rank-score', count(value)));
    return row;
}
function rankFiles(entries, metric, navigation, hasMeasures, limits) {
    const panel = element('section', 'fx-rank');
    // The bars speak the map's colours: the same bands, the same palette.
    const plugin = pluginSpec(metric);
    panel.dataset.palette = plugin ? bandScale(plugin) : metric === 'churn' ? 'neutral' : metric === 'missedLines' ? 'grade' : 'heat';
    const heading = rankTitle(metric);
    panel.append(element('h2', '', `${heading} by file`));
    if (!entries.length) {
        panel.append(element('p', 'fx-note', hasMeasures
            ? `No files with ${heading.toLowerCase()} above zero.`
            : `No measurements for ${heading.toLowerCase()} in this folder.`));
        return panel;
    }
    const list = element('ol', 'fx-ranking');
    const pages = pager('Ranking pages', render);
    // The longest bar is the highest value, whichever end of the scale the list starts from.
    const peak = scorePeak(entries.map(entry => hotspotScore(entry, metric)));
    function render() {
        const ranked = pages.slice(entries, maxRanked);
        list.start = pages.page * maxRanked + 1;
        list.replaceChildren(...ranked.map(entry => rankRow(entry, metric, navigation, peak, limits)));
    }
    panel.append(list, pages.section);
    render();
    return panel;
}
/** The Hotspots page: the folder's code map coloured by a metric, and its files ranked by it beside. */
export function hotspotView(details, navigation, settings, directory) {
    const view = element('div', 'fx-view');
    const choices = rankChoices(details.metrics.churnWindow?.lookbackDays);
    const linked = choices.find(([value]) => value === navigation.rank)?.[0];
    if (linked)
        settings.hotspot = linked;
    if (!choices.some(([value]) => value === settings.hotspot))
        settings.hotspot = 'complexity';
    const selector = choice('Rank by', choices, settings.hotspot);
    selector.label.classList.add('fx-field-bare');
    const content = element('div', 'fx-hotspot-content');
    const provenance = element('p', 'fx-note fx-churn-provenance');
    view.append(breadcrumbs('hotspots', navigation, directory), provenance, content);
    selector.select.addEventListener('change', () => {
        settings.hotspot = choices.find(([value]) => value === selector.select.value)?.[0] ?? 'complexity';
        history.replaceState(history.state, '', navigation.href('hotspots', { directory, rank: settings.hotspot }));
        render();
    });
    const files = details.metrics.files.filter(entry => inside(entry.path, directory));
    function render() {
        const metric = settings.hotspot;
        const caveat = metric === 'churn' ? churnCaveat(details.metrics.churnWindow) : '';
        provenance.hidden = !caveat;
        provenance.textContent = caveat;
        const hasMeasures = files.some(entry => hotspotScore(entry, metric) !== null);
        const mapSection = renderSunburst(details, { metric, directory, href: navigation.href, reshape: () => render(), controls: selector.label });
        content.replaceChildren(mapSection, rankFiles(ranked(details, files, metric), metric, navigation, hasMeasures, bandLimits(details, metric)));
    }
    // The ranking is the page's side column: its heading stands on the page title's baseline, as a sidebar's does.
    liftToTitle(content, ':scope > .fx-rank h2');
    render();
    return view;
}
