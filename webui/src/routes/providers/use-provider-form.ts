import { useEffect, useRef, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { z } from "zod";
import { createProvider, updateProvider } from "@/lib/api";
import type { Provider, ProviderTemplate } from "@/lib/api";
import { toast } from "sonner";
import {
  GEMINI_PROVIDER_TYPE,
  formatProviderTypes,
  getTemplateInitialConfig,
  mergeTemplateFields,
  mergeTemplateWithConfig,
  parseConfigJson,
  parseProviderTypes,
  stringifyConfigFields,
  type ConfigFieldMap,
} from "./provider-form-utils";

export const providerFormSchema = z.object({
  name: z.string().min(1, { message: "提供商名称不能为空" }),
  type: z
    .string()
    .min(1, { message: "提供商类型不能为空" })
    .refine((val) => parseProviderTypes(val).length > 0, {
      message: "请至少选择一个提供商类型",
    })
    .refine(
      (val) => {
        const types = parseProviderTypes(val);
        return !types.includes(GEMINI_PROVIDER_TYPE) || types.length === 1;
      },
      { message: "Google Gemini 仅支持单选" }
    ),
  config: z.string().min(1, { message: "配置不能为空" }),
  console: z.string().optional(),
  proxy: z.string().optional(),
  error_matcher: z.string().optional(),
});

export type ProviderFormValues = z.infer<typeof providerFormSchema>;

const defaultFormValues: ProviderFormValues = {
  name: "",
  type: "",
  config: "",
  console: "",
  proxy: "",
  error_matcher: "",
};

type UseProviderFormParams = {
  providerTemplates: ProviderTemplate[];
  refreshProviders: () => Promise<void> | void;
};

export const useProviderForm = ({
  providerTemplates,
  refreshProviders,
}: UseProviderFormParams) => {
  const [open, setOpen] = useState(false);
  const [editingProvider, setEditingProvider] = useState<Provider | null>(null);
  const [configFields, setConfigFields] = useState<ConfigFieldMap>({});
  const [structuredConfigEnabled, setStructuredConfigEnabled] = useState(false);
  const editedFieldsRef = useRef<ConfigFieldMap>({});
  const editingConfigRef = useRef<ConfigFieldMap | null>(null);

  const form = useForm<ProviderFormValues>({
    resolver: zodResolver(providerFormSchema),
    defaultValues: defaultFormValues,
  });

  const selectedProviderType = form.watch("type");

  useEffect(() => {
    if (!open) {
      setStructuredConfigEnabled(false);
      setConfigFields({});
      editedFieldsRef.current = {};
      editingConfigRef.current = null;
      return;
    }

    const selectedTypes = parseProviderTypes(selectedProviderType);
    if (selectedTypes.length === 0) {
      setStructuredConfigEnabled(false);
      setConfigFields({});
      return;
    }

    const templateFields = mergeTemplateFields(providerTemplates, selectedTypes);
    if (!templateFields) {
      setStructuredConfigEnabled(false);
      setConfigFields({});
      return;
    }

    const nextFields = editingConfigRef.current
      ? mergeTemplateWithConfig(templateFields, editingConfigRef.current, true)
      : { ...templateFields };

    for (const [key, value] of Object.entries(editedFieldsRef.current)) {
      if (Object.prototype.hasOwnProperty.call(nextFields, key)) {
        nextFields[key] = value;
      }
    }

    setConfigFields(nextFields);
    setStructuredConfigEnabled(true);
    form.setValue("config", stringifyConfigFields(nextFields));
  }, [open, selectedProviderType, providerTemplates, editingProvider, form]);

  const handleConfigFieldChange = (key: string, value: string) => {
    editedFieldsRef.current = { ...editedFieldsRef.current, [key]: value };
    setConfigFields((prev) => {
      const updatedFields = { ...prev, [key]: value };
      form.setValue("config", stringifyConfigFields(updatedFields), {
        shouldDirty: true,
        shouldValidate: true,
      });
      return updatedFields;
    });
  };

  const openEditDialog = (provider: Provider) => {
    editedFieldsRef.current = {};
    editingConfigRef.current = parseConfigJson(provider.Config);
    setEditingProvider(provider);
    form.reset({
      name: provider.Name,
      type: formatProviderTypes(parseProviderTypes(provider.Type)),
      config: provider.Config,
      console: provider.Console || "",
      proxy: provider.Proxy || "",
      error_matcher: provider.ErrorMatcher || "",
    });
    setOpen(true);
  };

  const openCreateDialog = () => {
    editedFieldsRef.current = {};
    editingConfigRef.current = null;

    if (providerTemplates.length === 0) {
      toast.error("暂无可用的提供商模板");
      return;
    }

    setEditingProvider(null);
    const firstTemplate = providerTemplates[0];
    form.reset({
      name: "",
      type: firstTemplate?.type ?? "",
      config: getTemplateInitialConfig(firstTemplate),
      console: "",
      proxy: "",
      error_matcher: "",
    });
    setOpen(true);
  };

  const submit = async (values: ProviderFormValues) => {
    const normalizedType = formatProviderTypes(parseProviderTypes(values.type));
    try {
      if (editingProvider) {
        await updateProvider(editingProvider.ID, {
          name: values.name,
          type: normalizedType,
          config: values.config,
          console: values.console || "",
          proxy: values.proxy || "",
          error_matcher: values.error_matcher || "",
        });
        toast.success(`提供商 ${values.name} 更新成功`);
        setEditingProvider(null);
      } else {
        await createProvider({
          name: values.name,
          type: normalizedType,
          config: values.config,
          console: values.console || "",
          proxy: values.proxy || "",
          error_matcher: values.error_matcher || "",
        });
        toast.success(`提供商 ${values.name} 创建成功`);
      }

      form.reset(defaultFormValues);
      setOpen(false);
      await refreshProviders();
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      toast.error(`${editingProvider ? "更新" : "创建"}提供商失败: ${message}`);
      console.error(err);
    }
  };

  return {
    form,
    open,
    setOpen,
    editingProvider,
    structuredConfigEnabled,
    configFields,
    openEditDialog,
    openCreateDialog,
    handleConfigFieldChange,
    submit,
  };
};
