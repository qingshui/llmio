import type { ProviderTemplate } from "@/lib/api";

export type ConfigFieldMap = Record<string, string>;

export const GEMINI_PROVIDER_TYPE = "gemini";

export const parseProviderTypes = (raw?: string | null): string[] => {
  if (!raw) return [];
  const seen = new Set<string>();
  const result: string[] = [];
  for (const part of raw.split(",")) {
    const trimmed = part.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    result.push(trimmed);
  }
  return result;
};

export const formatProviderTypes = (types: string[]): string =>
  parseProviderTypes(types.join(",")).join(",");

export const providerHasType = (
  raw: string | undefined | null,
  target: string
): boolean => parseProviderTypes(raw).includes(target.trim());

export const toggleProviderType = (currentRaw: string, toggled: string): string => {
  const current = parseProviderTypes(currentRaw);
  const isSelected = current.includes(toggled);
  if (toggled === GEMINI_PROVIDER_TYPE) {
    return isSelected ? "" : GEMINI_PROVIDER_TYPE;
  }
  const withoutGemini = current.filter((item) => item !== GEMINI_PROVIDER_TYPE);
  if (isSelected) {
    return withoutGemini.filter((item) => item !== toggled).join(",");
  }
  return [...withoutGemini, toggled].join(",");
};

export const parseConfigJson = (raw?: string | null): ConfigFieldMap | null => {
  if (!raw) return null;

  try {
    const parsed = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
      return null;
    }

    const entries: [string, string][] = [];
    for (const [key, value] of Object.entries(parsed)) {
      if (["string", "number", "boolean"].includes(typeof value)) {
        entries.push([key, String(value)]);
        continue;
      }
      return null;
    }

    return Object.fromEntries(entries);
  } catch {
    return null;
  }
};

export const stringifyConfigFields = (fields: ConfigFieldMap) =>
  JSON.stringify(fields, null, 2);

export const mergeTemplateFields = (
  templates: ProviderTemplate[],
  selectedTypes: string[]
): ConfigFieldMap | null => {
  const merged: ConfigFieldMap = {};
  let matchedAny = false;
  for (const type of selectedTypes) {
    const template = templates.find((item) => item.type === type);
    const fields = parseConfigJson(template?.template);
    if (!fields) continue;
    matchedAny = true;
    for (const [key, value] of Object.entries(fields)) {
      if (!Object.prototype.hasOwnProperty.call(merged, key)) {
        merged[key] = value;
      }
    }
  }
  return matchedAny ? merged : null;
};

export const mergeTemplateWithConfig = (
  templateFields: ConfigFieldMap,
  existingConfig: ConfigFieldMap | null,
  preserveUnknownKeys: boolean
): ConfigFieldMap => {
  if (!existingConfig) {
    return templateFields;
  }

  if (preserveUnknownKeys) {
    return { ...templateFields, ...existingConfig };
  }

  const merged: ConfigFieldMap = {};
  for (const [key, value] of Object.entries(templateFields)) {
    merged[key] = Object.prototype.hasOwnProperty.call(existingConfig, key)
      ? existingConfig[key]
      : value;
  }
  return merged;
};

export const getTemplateInitialConfig = (template?: ProviderTemplate): string => {
  if (!template) {
    return "";
  }

  const parsed = parseConfigJson(template.template);
  return parsed ? stringifyConfigFields(parsed) : template.template;
};

export const getConfigBaseUrl = (config: string): string => {
  const parsed = parseConfigJson(config);
  return parsed?.base_url ?? "未设置";
};
