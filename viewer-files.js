import { diagnosticsView } from './viewer-diagnostics.js?v=f769585f46f76a825df3b7e4de2913272303e981c67b4e0d55bbbf6393176d63';
import { parentPath } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { fileView } from './viewer-file-source.js?v=a715547fec61cb564d8ea47aaf7e7eb156edc47afaa378dc5612742003d2b8cc';
import { hotspotView } from './viewer-hotspots.js?v=cef8366cfbb1b5d81a3aacaf4c8f8b667e34617c43e0f604d471fb213cf00d16';
import { useDetails } from './viewer-inspection.js?v=70173649dbae9fa29ba479c7461f4d71dd77cba28ef5a63e5589580956e4a004';
import { issuesView } from './viewer-issues.js?v=69a2796123670f05557a803b4a67f926e45b5b56085023a74da24e5670ff6df7';
import { metricsView } from './viewer-metrics-view.js?v=3d4c40f5ffa4309c022e165661cd3dca6dbdda36db0c6928ec88545cae919d4c';
/**
 * The finding categories Repometry counts as code smells, mirroring core's quality summary (structure and
 * duplication), so the Overview's smell count links to exactly the findings it counts.
 */
export const codeSmellCategories = ['structure', 'duplication'];
/** The finding categories behind the security level, as the Overview's security column counts them. */
export const securityCategories = ['security', 'dependency', 'secret', 'infrastructure'];
const preferences = new WeakMap();
/** A reader's choices on these pages, kept per container while the viewer stays open. */
function preferencesOf(container, details) {
    // A small codebase reads best as one flat list; a large one starts from its folders.
    const settings = preferences.get(container) ?? { mode: details.metrics.files.length <= 1000 ? 'list' : 'tree', sort: 0, ascending: true,
        hotspot: 'complexity', columns: new Map(), unanalysed: false };
    preferences.set(container, settings);
    return settings;
}
/** The pages that read one inspection: Metrics (or an open file), Hotspots, Findings and Diagnostics. */
export function renderFileView(container, view, details, navigation) {
    useDetails(details);
    const settings = preferencesOf(container, details);
    const selectedFile = details.metrics.files.find(file => file.path === navigation.file);
    const requested = selectedFile && view === 'metrics' ? parentPath(selectedFile.path) : navigation.directory;
    const directory = details.metrics.directories.find(entry => entry.path === requested)?.path ?? '';
    const pages = {
        metrics: () => selectedFile && navigation.source
            ? fileView(details, navigation, selectedFile, navigation.source)
            : metricsView(details, navigation, settings, directory, selectedFile),
        hotspots: () => hotspotView(details, navigation, settings, directory),
        issues: () => issuesView(details, navigation),
        diagnostics: () => diagnosticsView(details, navigation),
    };
    container.replaceChildren(pages[view]());
}
