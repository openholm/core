// @openholm/admin-sdk: what a module's admin extension may use of the admin. Nothing else of the admin source is
// public. The admin serves it as a shared module of the page (its import map), so an extension shares the admin's
// React, router, query client, contexts and styles; a bundle never holds a copy.
export { SDK_VERSION } from "./version";
export { defineExtension } from "./define";
export type { Extension, ExtensionDef, JSONSchema, ScreenProps, WidgetProps } from "./types";
export { useAdmin } from "./useAdmin";
export type { AdminContext } from "./useAdmin";
export { adminUrl, useApi } from "./api";
export type { Api } from "./api";
export { ApiError } from "../api/errors";
export type { Problem } from "../api/errors";
export { t } from "../i18n/t";
export { formatDate, formatDateTime } from "../content/format";
export { useLeaveGuard } from "../shell/useLeaveGuard";
export { Link, useNavigate } from "react-router";
export { PageHead } from "../settings/PageHead";
export type { PageHeadProps } from "../settings/PageHead";
// The class names of the screen frame the settings screens use: page, intro, toolbar, search, mono, muted, nowrap,
// dialogBody, dialogText, sec, secHead ...
export { default as frame } from "../settings/area.module.css";
// The class names of the kit's form controls: control (a text input's box), for widgets that draw their own inputs.
export { default as control } from "../ui/control.module.css";
export {
  Breadcrumbs,
  Button,
  Checkbox,
  Combobox,
  ConfirmDialog,
  EmptyState,
  Field,
  IconButton,
  InlineAlert,
  Menu,
  Modal,
  Repeater,
  Segmented,
  Select,
  Skeleton,
  StatusPill,
  Switch,
  Table,
  Tabs,
  TextArea,
  TextField,
  useConfirm,
  useToast,
} from "../ui";
export type {
  ButtonProps,
  CheckboxProps,
  ComboboxProps,
  ConfirmOptions,
  Crumb,
  EmptyStateProps,
  FieldProps,
  InlineAlertProps,
  MenuItem,
  ModalProps,
  PushOptions,
  RepeaterProps,
  SegmentedOption,
  SegmentedProps,
  SelectOption,
  SelectProps,
  SwitchProps,
  TableColumn,
  TableProps,
  TabItem,
  TextAreaProps,
  TextFieldProps,
} from "../ui";
