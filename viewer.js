import { createCommitPicker } from './viewer-commit-picker.js?v=66cbe0df0a191389be54d59e6d2588182389d9e5421085df6cc53b279e9fafb4';
import { emptyDependencies } from './viewer-dependency-aside.js?v=64f688b6862620a0113b196ee82aa8f2a85f67ce90685fd7ae7ea888b45f3dfa';
import { dependencyCounts, loadDependencies, loadedDependencies } from './viewer-dependency-data.js?v=479574fc48fa21e9e72dfd24c3cfee8539e69bf916efd9e5d4b2c8084fda5078';
import { dependenciesView } from './viewer-dependencies.js?v=e32abee2978b725865f8b8df6ff8db139a7ba26db939f565c1a551ee9a24f8e4';
import { loadViewerData, ViewerSummaryChanged } from './viewer-data.js?v=cd793c27fca1df3d64eab3168e5e3c9fc2e9df4bb2456d0bf2f393a0d31bd618';
import { byId, notice } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { renderFileView } from './viewer-files.js?v=2a4312707ee4cb0336560799f1cd0dc6b4848507518921002c05905d837e2ed0';
import { useCatalog } from './viewer-metrics.js?v=ca4297acac048174add2c1c460ef459c8c1fb38b593e8a9918d5254868fb959d';
import { renderInspection, renderQuality, renderRepository, renderScannerContext } from './viewer-overview-cards.js?v=0832ee1cd1b589f667e9cafa21b18e0801bfbfa81dfebf25788069dfae321f15';
import { overviewStub, renderOverviewHotspots } from './viewer-overview-hotspots.js?v=b3515b355a969af8dd065df0a1f60ed8f06117435193a50dd3af809f4ef4eb59';
import { renderLead } from './viewer-overview-lead.js?v=2a6575e791e82267a8e534adc45513cc3b07a9d5305ec2c9cf67cf641014383f';
import { renderProfile } from './viewer-profile.js?v=f67c7a7a43c3d9f8305cb5f963a0db8c50663922e420d4fe4ded3dd1e3df842d';
import { renderDiffCoverageTrend } from './viewer-pull-trend.js?v=65b4a0acd601814d83dd31c29fe704e0a1d7a5b975acc4e6f1da0990e4cfeeec';
import { renderPulls } from './viewer-pulls.js?v=43a5e953a125701588ab31a9808b0885744dcf7eae5a4cac0bf211b30e8797bd';
import { areaHash, href, isFilePage, needsDetails, readRoute } from './viewer-route.js?v=79ce09a33a3b7b7f896afeb9e662049bbd73c46ca37a78e7be8031baf4499bca';
import { areaMetrics, areaOf, firstArea, readOptional, renderTrend, showPage, showTab, showTitle, updateDetailsTabs, updateTabs, verdictTabs } from './viewer-shell.js?v=5b6be153d6a13e00f1baba1acbd4248dbee22a80ed453cab56ecef0b8d852ec3';
import { loadSource, sourcePage, useSources } from './viewer-source.js?v=72ff9aabc797751938002621bac03fae535a5c7b5e67e21d3efa9fc4332571ba';
import { renderTrendsPage } from './viewer-trends.js?v=5cebb8e6b06541513a726e070548f6d5566c5a78fb4c85ece016c9355e53d3db';
const mode = document.querySelector('meta[name="repometry-view"]')?.content;
showTitle();
document.querySelector('.skip')?.addEventListener('click', (event) => {
    event.preventDefault();
    byId('main').focus();
});
const message = byId('message');
try {
    const data = await loadViewerData(mode);
    if (data.reports.length === 0)
        message.textContent = 'No commit inspections yet.';
    else
        start(data);
}
catch {
    message.textContent = 'Could not load inspection history.';
}
function start(data) {
    const { reports, quality, context, counts, pullReviewCount, branch, metrics, sources, loadDetails } = data;
    useCatalog(metrics);
    useSources(sources);
    renderRepository(sources);
    const commits = new Set(reports.map(report => report.sha));
    const bySha = new Map(reports.map(report => [report.sha, report]));
    const cached = new Map();
    const pending = new Map();
    const compact = window.matchMedia('(max-width: 43rem)');
    const history = { quality, context };
    let pulls;
    let revision = 0;
    const route = () => readRoute(location.hash, commits, reports[0].sha);
    // A link to an area, as a badge's, opens the Overview on it.
    const linkedArea = route().area;
    let chartMetric = linkedArea ? areaMetrics[linkedArea] : firstArea(data);
    function selectedDetails(sha) {
        const existing = pending.get(sha);
        if (existing)
            return existing;
        const request = loadDetails(sha).catch(error => {
            if (error instanceof ViewerSummaryChanged && route().sha === sha)
                location.reload();
            return null;
        }).then(asset => {
            if (!asset) {
                pending.delete(sha);
                return null;
            }
            cached.set(sha, asset.inspection);
            if (asset.context)
                context[sha] = { ...asset.context, boundary: context[sha]?.boundary ?? asset.context.boundary };
            return asset;
        });
        pending.set(sha, request);
        return request;
    }
    const commit = createCommitPicker(byId('commit-control'), reports, sha => {
        const { page, view, period } = route();
        location.hash = href({ page, sha, view, period });
    }, branch);
    const markVerdict = verdictTabs(metric => {
        chartMetric = metric;
        // The address names the area, so a copied link opens it; replacing it keeps the tabs out of the back button.
        const area = areaOf(metric);
        if (area && route().page === 'overview')
            window.history.replaceState(window.history.state, '', areaHash(location.hash, area));
        const { sha } = route();
        renderTrend(trendData(), bySha.get(sha), chartMetric, compact.matches);
        renderLead(reports, bySha.get(sha), history, chartMetric, cached.get(sha));
        const details = cached.get(sha);
        if (details)
            renderOverviewHotspots(details, sha, chartMetric, context[sha]?.security !== undefined, quality[sha]?.legal);
    });
    markVerdict(chartMetric);
    commit.hidden = false;
    for (const item of document.querySelectorAll('[data-loaded]'))
        item.hidden = false;
    function trendData() {
        return {
            reports, quality, context, compact: compact.matches, reviews: pullReviewCount,
            link: (sha, view, period) => href({ page: 'trends', sha, view, period }),
        };
    }
    function refreshTabs(page, sha, version, detail) {
        const row = counts[sha];
        if (row)
            updateTabs(page, row.findingCount, row.diagnosticCount);
        else if (cached.has(sha))
            updateDetailsTabs(page, cached.get(sha));
        showTab('pulls', pullReviewCount > 0 || page === 'pulls');
        void detail?.then(asset => {
            if (!asset || version !== revision)
                return;
            updateDetailsTabs(page, asset.inspection);
            renderScannerContext(context[sha], sha, { counts: dependencyCounts(bySha.get(sha)), findings: asset.inspection.findings });
        });
    }
    /** Pull request reviews load once, on the first page that needs them. */
    function withPulls(target, version, show) {
        notice(target, 'Loading saved pull request reviews…');
        pulls ??= readOptional('./pulls.json?v=31f43af0eb1a02bc39340aa58fd04b2a9a1b128b3403bbf40f75126b62b00f23').then(bundle => bundle?.schema === 'urn:repometry:schema:pull-reviews:1' ? bundle.reviews : null);
        void pulls.then(records => {
            if (version === revision)
                show(records);
        });
    }
    function showTrends(current, report, version) {
        const slot = renderTrendsPage(byId('trends-content'), trendData(), report, current.view === 'advisories' ? undefined : current.view, current.period);
        if (!slot)
            return;
        withPulls(slot, version, records => {
            if (records?.length)
                renderDiffCoverageTrend(slot, records);
            else
                notice(slot, 'No saved pull request reviews yet.');
        });
    }
    function showPulls(version) {
        const target = byId('pulls');
        withPulls(target, version, records => {
            if (records)
                renderPulls(target, records);
            else
                notice(target, 'Could not load saved pull request reviews.');
        });
    }
    /** The profile draws at once from the summary, and again with the details: exclusions, rules and ignores. */
    function showSettings(report, version, detail) {
        const newest = reports[0];
        const draw = (details) => renderProfile(byId('settings-content'), {
            report, context: context[report.sha], details,
            latest: { report: newest, quality: quality[newest.sha], context: context[newest.sha] },
        });
        draw(cached.get(report.sha));
        if (!cached.has(report.sha))
            void detail?.then(asset => {
                if (asset && version === revision)
                    draw(asset.inspection);
            });
    }
    /** The Dependencies page: the details name the package list, which loads only here, once per path. */
    function showDependencies(target, details, current, sha, version) {
        const path = details.dependencyAsset;
        // The summary's counts say whether the advisory check ran and whether the inspection looked for lockfiles at all.
        const counts = dependencyCounts(bySha.get(sha));
        if (path === undefined) {
            target.replaceChildren(emptyDependencies(counts));
            return;
        }
        const draw = (inventory) => target.replaceChildren(dependenciesView(details, inventory, current, route => href({ ...route, sha }), counts));
        const ready = loadedDependencies(path);
        if (ready) {
            draw(ready);
            return;
        }
        notice(target, 'Loading dependencies…');
        void loadDependencies(path).then(inventory => {
            if (version !== revision)
                return;
            if (inventory)
                draw(inventory);
            else
                notice(target, 'Could not load the dependency list.');
        });
    }
    /** The Overview's hotspots, or a page that reads one inspection, drawn once its details are here. */
    function showDetails(current, report, version, detail) {
        const page = current.page;
        const target = byId(page === 'overview' ? 'overview-hotspot-list' : `${page}-content`);
        const display = (details) => {
            if (page === 'dependencies') {
                showDependencies(target, details, current, report.sha, version);
                return;
            }
            if (isFilePage(page)) {
                renderFileView(target, page, details, {
                    directory: current.directory ?? '', file: current.file ?? '', query: current.query, group: current.group, line: current.line,
                    category: current.category, level: current.level, rank: current.rank, layer: current.layer,
                    source: path => loadSource(report.sha, path),
                    sourcePage: (path, line) => sourcePage(report.sha, path, line),
                    href: (destination, options) => href({ page: destination, sha: report.sha, ...options }),
                });
                return;
            }
            // The details name the most complex function, so its figure can now lead to its line.
            renderLead(reports, report, history, chartMetric, details);
            renderOverviewHotspots(details, report.sha, chartMetric, context[report.sha]?.security !== undefined, quality[report.sha]?.legal);
        };
        const existing = cached.get(report.sha);
        if (existing) {
            display(existing);
            return;
        }
        if (page === 'overview')
            overviewStub(report.sha);
        else
            notice(target, 'Loading inspection details…');
        void detail?.then(asset => {
            if (version !== revision)
                return;
            if (asset)
                display(asset.inspection);
            else
                notice(target, 'Could not load inspection details.');
        });
    }
    function render() {
        const current = route();
        const version = ++revision;
        const report = bySha.get(current.sha);
        const { page } = current;
        const linked = current.area && areaMetrics[current.area];
        if (page === 'overview' && linked && linked !== chartMetric) {
            chartMetric = linked;
            markVerdict(chartMetric);
        }
        commit.set(report.sha);
        commit.hidden = page === 'pulls';
        showPage(current);
        renderInspection(report);
        renderQuality(report, quality[report.sha]);
        if (page === 'overview')
            renderLead(reports, report, history, chartMetric, cached.get(report.sha));
        renderScannerContext(context?.[current.sha], report.sha, { counts: dependencyCounts(report), findings: cached.get(report.sha)?.findings });
        const detail = needsDetails(page) ? selectedDetails(report.sha) : undefined;
        refreshTabs(page, report.sha, version, detail);
        if (page === 'overview')
            renderTrend(trendData(), report, chartMetric, compact.matches);
        if (page === 'trends')
            showTrends(current, report, version);
        else if (page === 'pulls')
            showPulls(version);
        else if (page === 'settings')
            showSettings(report, version, detail);
        else
            showDetails(current, report, version, detail);
    }
    window.addEventListener('hashchange', render);
    compact.addEventListener('change', render);
    message.hidden = true;
    render();
}
