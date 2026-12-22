// JSON text copied from openholm.com/modules/blocks/defs.go, pages/pages.go and seo/fields.go (Go raw strings, so \\ stays as is).
type Schema = Record<string, unknown>;

const spansText = String.raw`{
  "type": "array",
  "minItems": 1,
  "items": {
    "type": "object",
    "additionalProperties": false,
    "required": ["text"],
    "properties": {
      "text": {"type": "string"},
      "marks": {"type": "array", "items": {"type": "string"}},
      "href": {"type": "string", "pattern": "^(/([^/\\\\\\t\\r\\n]|$)|https://|mailto:)"},
      "docref": {
        "type": "object",
        "additionalProperties": false,
        "required": ["type", "doc"],
        "properties": {
          "type": {"type": "string", "minLength": 1, "maxLength": 100},
          "doc": {"type": "string", "minLength": 1, "maxLength": 100}
        }
      },
      "mediaref": {
        "type": "object",
        "additionalProperties": false,
        "required": ["id"],
        "properties": {"id": {"type": "string", "pattern": "^[0-9a-f]{12}$"}}
      }
    },
    "not": {"anyOf": [{"required": ["href", "docref"]}, {"required": ["href", "mediaref"]}, {"required": ["docref", "mediaref"]}]}
  }
}`;

export const paragraphSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["spans"],
  "properties": {"spans": {"$ref": "#/$defs/spans"}},
  "$defs": {"spans": ` + spansText + String.raw`}
}`);

export const headingSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["level", "spans"],
  "properties": {
    "level": {"type": "integer", "minimum": 2, "maximum": 4},
    "spans": {"$ref": "#/$defs/spans"}
  },
  "$defs": {"spans": ` + spansText + String.raw`}
}`);

export const heroSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["title"],
  "properties": {
    "eyebrow": {"type": "string", "maxLength": 80},
    "title": {"type": "string", "minLength": 1, "maxLength": 200},
    "lead": {"type": "string", "maxLength": 600},
    "action": {
      "type": "object",
      "additionalProperties": false,
      "required": ["label", "href"],
      "properties": {
        "label": {"type": "string", "minLength": 1, "maxLength": 60},
        "href": {"type": "string", "pattern": "^(/([^/\\\\]|$)|https://)"}
      }
    }
  }
}`);

export const quoteSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["spans"],
  "properties": {
    "spans": {"$ref": "#/$defs/spans"},
    "attribution": {"type": "string", "maxLength": 200}
  },
  "$defs": {"spans": ` + spansText + String.raw`}
}`);

export const codeSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["text"],
  "properties": {
    "text": {"type": "string", "maxLength": 20000},
    "language": {"type": "string", "maxLength": 40}
  }
}`);

export const listSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["style", "items"],
  "properties": {
    "style": {"type": "string", "enum": ["bullet", "number"]},
    "start": {"type": "integer", "minimum": 1},
    "items": {
      "type": "array",
      "minItems": 1,
      "maxItems": 200,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["spans"],
        "properties": {"spans": {"$ref": "#/$defs/spans"}}
      }
    }
  },
  "$defs": {"spans": ` + spansText + String.raw`}
}`);

export const dividerSchema: Schema = JSON.parse(String.raw`{"type": "object", "additionalProperties": false}`);

export const pageFieldsSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["title"],
  "properties": {
    "title": {"type": "string", "title": "Title", "x-openholm-label": "pages.field.title", "minLength": 1, "maxLength": 200},
    "description": {"type": "string", "title": "Description", "x-openholm-label": "pages.field.description", "maxLength": 300},
    "seo": {
      "type": "object",
      "title": "SEO",
      "additionalProperties": false,
      "properties": {
        "title": {"type": "string", "title": "SEO title", "maxLength": 200},
        "noindex": {"type": "boolean", "title": "Hide from search engines"},
        "canonical": {"type": "string", "title": "Canonical URL", "maxLength": 500, "pattern": "^(https://\\S+)?$"},
        "socialTitle": {"type": "string", "title": "Social title", "maxLength": 200},
        "socialDescription": {"type": "string", "title": "Social description", "maxLength": 300},
        "image": {"type": "object", "title": "Social image", "x-openholm-widget": "media", "x-openholm-media": {"types": ["image"], "pair": false},
          "additionalProperties": false, "required": ["id"], "properties": {"id": {"type": "string"}, "alt": {"type": "string", "maxLength": 300}}}
      }
    }
  }
}`);

// A project-like type (openholm.com/modules/portfolio/fields.go, shortened): its meta description is `summary`, and the
// schema has no `description` it would allow.
export const projectFieldsSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["title"],
  "properties": {
    "title": {"type": "string", "title": "Title", "x-openholm-label": "portfolio.field.title", "minLength": 1, "maxLength": 200},
    "summary": {"type": "string", "title": "Summary", "x-openholm-label": "portfolio.field.summary", "maxLength": 500},
    "role": {"type": "string", "title": "Role", "x-openholm-label": "portfolio.field.role", "maxLength": 200},
    "seo": {
      "type": "object",
      "title": "SEO",
      "additionalProperties": false,
      "properties": {
        "title": {"type": "string", "title": "SEO title", "maxLength": 200},
        "noindex": {"type": "boolean", "title": "Hide from search engines"}
      }
    }
  }
}`);

// blog.post (openholm.com/modules/blog/fields.go, shortened: no seo): date is the date-time widget; category, author and
// related are shared by every language ("x-openholm-shared"); tags are per language.
export const blogPostFieldsSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["title"],
  "properties": {
    "title": {"type": "string", "title": "Title", "x-openholm-label": "blog.field.title", "minLength": 1, "maxLength": 200},
    "summary": {"type": "string", "title": "Summary", "x-openholm-label": "blog.field.summary", "maxLength": 500, "x-openholm-widget": "lead", "x-openholm-placeholder": "blog.field.summary.placeholder", "x-openholm-help": "blog.field.summary.help"},
    "date": {"type": "string", "format": "date-time", "pattern": "^$|^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$", "x-openholm-widget": "datetime", "title": "Publish date", "x-openholm-label": "blog.field.date"},
    "category": {"items": {"maxLength": 100, "minLength": 1, "type": "string"}, "maxItems": 1, "title": "Category", "type": "array", "uniqueItems": true, "x-openholm-shared": true, "x-openholm-terms": {"vocabulary": "blog_categories", "max": 1, "create": true}, "x-openholm-widget": "terms"},
    "tags": {"type": "array", "title": "Tags", "x-openholm-widget": "terms", "x-openholm-terms": {"vocabulary": "blog_tags", "max": 0, "create": true}, "uniqueItems": true, "items": {"type": "string", "minLength": 1, "maxLength": 100}},
    "author": {"maxLength": 64, "title": "Author", "type": "string", "x-openholm-ref": {"types": ["blog.author"], "max": 1}, "x-openholm-shared": true, "x-openholm-widget": "ref"},
    "related": {"items": {"maxLength": 64, "type": "string"}, "maxItems": 6, "title": "Related posts", "type": "array", "uniqueItems": true, "x-openholm-ref": {"types": ["blog.post"], "max": 6}, "x-openholm-shared": true, "x-openholm-widget": "ref"}
  }
}`);

// blog.author (openholm.com/modules/blog/fields.go, shortened).
export const blogAuthorFieldsSchema: Schema = JSON.parse(String.raw`{
  "type": "object",
  "additionalProperties": false,
  "required": ["title"],
  "properties": {
    "title": {"type": "string", "title": "Name", "x-openholm-label": "blog.field.name", "minLength": 1, "maxLength": 200},
    "role": {"type": "string", "title": "Role", "x-openholm-label": "blog.field.role", "maxLength": 120}
  }
}`);
