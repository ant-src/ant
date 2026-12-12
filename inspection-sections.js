import { unpackJson } from './compact-json.js?v=24eb9d730f40d1071a5aba9bce38160c079d815ae01e693ef3ba64d80f515bd4';
import { isInspectionRecord } from './inspection-records.js?v=82c01ba5d7f77d39eed159d616f9ffeb97b672f08ec46eff20c238bae43d1380';
export const inspectionSectionsSchema = 'urn:repometry:schema:viewer-inspection-sections:1';
export const inspectionSectionsRoute = /^details\/sections-[a-f0-9]{64}\.json$/;
const sectionNames = new Set(['inspection.profile', 'inspection.components', 'metrics.catalog', 'metrics.languages']);
export function sharedInspectionSections(records) {
    return Object.fromEntries(Object.entries(records).filter(([key]) => sectionNames.has(key)));
}
export function withSharedInspectionSections(records, path) {
    return { ...Object.fromEntries(Object.entries(records).filter(([key]) => !sectionNames.has(key))), sections: path };
}
export function readInspectionSections(text) {
    const data = unpackJson(JSON.parse(text));
    if (!isInspectionRecord(data) || data.schema !== inspectionSectionsSchema || !isInspectionRecord(data.sections)) {
        throw new Error('Invalid inspection sections');
    }
    if (!Object.keys(data.sections).every(key => sectionNames.has(key)))
        throw new Error('Invalid shared inspection section');
    return data.sections;
}
