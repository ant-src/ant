import { isInspectionPathKey, isInspectionRecord } from './inspection-records.js?v=82c01ba5d7f77d39eed159d616f9ffeb97b672f08ec46eff20c238bae43d1380';
const pathFields = new Set(['m', 'd', 'f', 'x', 'c']);
/** Path rows are full records in frames. In a change, null removes just one field. */
export function recordChanges(previous, current) {
    const set = {};
    for (const [key, value] of Object.entries(current)) {
        const before = previous[key];
        if (isInspectionPathKey(key) && isInspectionRecord(value) && isInspectionRecord(before)) {
            const fields = {};
            for (const [field, next] of Object.entries(value)) {
                if (changed(before[field], next))
                    fields[field] = next;
            }
            for (const field of Object.keys(before))
                if (!Object.hasOwn(value, field))
                    fields[field] = null;
            if (Object.keys(fields).length)
                set[key] = fields;
        }
        else if (changed(before, value)) {
            set[key] = value;
        }
    }
    const drop = Object.keys(previous).filter(key => !Object.hasOwn(current, key));
    return { set, drop };
}
function changed(before, after) {
    return before !== after && JSON.stringify(before) !== JSON.stringify(after);
}
export function applyInspectionChanges(records, set, drop, fieldChanges) {
    for (const key of drop ?? []) {
        if (!Object.hasOwn(records, key) || Object.hasOwn(set, key))
            throw new Error('Invalid inspection deletion');
        delete records[key];
    }
    for (const [key, value] of Object.entries(set)) {
        records[key] = fieldChanges && isInspectionPathKey(key) ? applyPathChange(records[key], value) : value;
    }
}
function applyPathChange(previous, change) {
    if (!isInspectionRecord(change) || !Object.keys(change).length)
        throw new Error('Invalid inspection field change');
    if (previous !== undefined && !isInspectionRecord(previous))
        throw new Error('Invalid inspection path record');
    const fields = { ...previous };
    for (const [name, value] of Object.entries(change)) {
        if (!pathFields.has(name))
            throw new Error('Invalid inspection path field');
        if (value !== null)
            fields[name] = value;
        else if (!Object.hasOwn(fields, name))
            throw new Error('Invalid inspection field deletion');
        else
            delete fields[name];
    }
    if (!Object.keys(fields).length)
        throw new Error('Invalid empty inspection path record');
    return fields;
}
