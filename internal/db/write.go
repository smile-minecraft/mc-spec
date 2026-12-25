package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// ErrMissingAuthorityTier is returned when a record reaches the writer without
// an authority tier. Every stored row must carry one.
var ErrMissingAuthorityTier = errors.New("db: record has no authority tier")

// packDefaults returns the stored pack metadata, or the zero value when the
// pack has no metadata row yet.
func (d *DB) packDefaults(ctx context.Context) (schema.PackMetadata, error) {
	meta, err := d.PackMetadata(ctx)
	if errors.Is(err, ErrNoPackMetadata) {
		return schema.PackMetadata{}, nil
	}
	if err != nil {
		return schema.PackMetadata{}, err
	}
	return meta, nil
}

const packetUpsert = `INSERT INTO packets (
    packet_id, name, canonical_name, namespace, direction, state, protocol_version,
    minecraft_version, field_count, fields_json, summary, source, authority_tier, source_url, license
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(minecraft_version, state, direction, packet_id) DO UPDATE SET
    name             = excluded.name,
    canonical_name   = excluded.canonical_name,
    namespace        = excluded.namespace,
    protocol_version = excluded.protocol_version,
    field_count      = excluded.field_count,
    fields_json      = excluded.fields_json,
    summary          = excluded.summary,
    source           = excluded.source,
    authority_tier   = excluded.authority_tier,
    source_url       = excluded.source_url,
    license          = excluded.license`

// UpsertPacket inserts or replaces one protocol packet.
func (d *DB) UpsertPacket(ctx context.Context, p schema.Packet) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	p.ApplyDefaults(meta)
	if p.AuthorityTier == "" {
		return fmt.Errorf("%w: packet %s", ErrMissingAuthorityTier, p.Name)
	}
	if p.Namespace == "" {
		p.Namespace = "minecraft"
	}
	if p.State == "" {
		p.State = "play"
	}
	if p.FieldsJSON == "" {
		p.FieldsJSON = "[]"
	}
	_, err = d.sql.ExecContext(ctx, packetUpsert,
		p.PacketID, p.Name, p.CanonicalName, p.Namespace, p.Direction, p.State, p.ProtocolVersion,
		p.MinecraftVersion, p.FieldCount, p.FieldsJSON, p.Summary, p.Source, string(p.AuthorityTier),
		p.SourceURL, p.License,
	)
	if err != nil {
		return fmt.Errorf("db: upsert packet %q: %w", p.Name, err)
	}
	return nil
}

// UpsertPackets inserts or replaces many packets inside one transaction.
func (d *DB) UpsertPackets(ctx context.Context, packets []schema.Packet) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	return d.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, packetUpsert)
		if err != nil {
			return fmt.Errorf("db: prepare packet upsert: %w", err)
		}
		defer stmt.Close()
		for _, p := range packets {
			p.ApplyDefaults(meta)
			if p.AuthorityTier == "" {
				return fmt.Errorf("%w: packet %s", ErrMissingAuthorityTier, p.Name)
			}
			if p.Namespace == "" {
				p.Namespace = "minecraft"
			}
			if p.State == "" {
				p.State = "play"
			}
			if p.FieldsJSON == "" {
				p.FieldsJSON = "[]"
			}
			if _, err := stmt.ExecContext(ctx,
				p.PacketID, p.Name, p.CanonicalName, p.Namespace, p.Direction, p.State, p.ProtocolVersion,
				p.MinecraftVersion, p.FieldCount, p.FieldsJSON, p.Summary, p.Source, string(p.AuthorityTier),
				p.SourceURL, p.License,
			); err != nil {
				return fmt.Errorf("db: upsert packet %q: %w", p.Name, err)
			}
		}
		return nil
	})
}

const registryUpsert = `INSERT INTO registries (
    registry, key, namespace, path, numeric_id, protocol_id, default_properties_json,
    block_states_json, tags_json, summary, minecraft_version, source, authority_tier,
    source_url, license
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(minecraft_version, registry, key) DO UPDATE SET
    namespace               = excluded.namespace,
    path                    = excluded.path,
    numeric_id              = excluded.numeric_id,
    protocol_id             = excluded.protocol_id,
    default_properties_json = excluded.default_properties_json,
    block_states_json       = excluded.block_states_json,
    tags_json               = excluded.tags_json,
    summary                 = excluded.summary,
    source                  = excluded.source,
    authority_tier          = excluded.authority_tier,
    source_url              = excluded.source_url,
    license                 = excluded.license`

// UpsertRegistryEntry inserts or replaces one registry entry.
func (d *DB) UpsertRegistryEntry(ctx context.Context, r schema.RegistryEntry) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	r.ApplyDefaults(meta)
	if r.AuthorityTier == "" {
		return fmt.Errorf("%w: registry %s/%s", ErrMissingAuthorityTier, r.Registry, r.Key)
	}
	if r.Namespace == "" {
		r.Namespace = "minecraft"
	}
	if r.DefaultPropertiesJSON == "" {
		r.DefaultPropertiesJSON = "{}"
	}
	if r.BlockStatesJSON == "" {
		r.BlockStatesJSON = "[]"
	}
	if r.TagsJSON == "" {
		r.TagsJSON = "[]"
	}
	_, err = d.sql.ExecContext(ctx, registryUpsert,
		r.Registry, r.Key, r.Namespace, r.Path, r.NumericID, r.ProtocolID, r.DefaultPropertiesJSON,
		r.BlockStatesJSON, r.TagsJSON, r.Summary, r.MinecraftVersion, r.Source, string(r.AuthorityTier),
		r.SourceURL, r.License,
	)
	if err != nil {
		return fmt.Errorf("db: upsert registry entry %q: %w", r.Key, err)
	}
	return nil
}

// UpsertRegistryEntries inserts or replaces many registry entries inside one
// transaction.
func (d *DB) UpsertRegistryEntries(ctx context.Context, entries []schema.RegistryEntry) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	return d.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, registryUpsert)
		if err != nil {
			return fmt.Errorf("db: prepare registry upsert: %w", err)
		}
		defer stmt.Close()
		for _, r := range entries {
			r.ApplyDefaults(meta)
			if r.AuthorityTier == "" {
				return fmt.Errorf("%w: registry %s/%s", ErrMissingAuthorityTier, r.Registry, r.Key)
			}
			if r.Namespace == "" {
				r.Namespace = "minecraft"
			}
			if r.DefaultPropertiesJSON == "" {
				r.DefaultPropertiesJSON = "{}"
			}
			if r.BlockStatesJSON == "" {
				r.BlockStatesJSON = "[]"
			}
			if r.TagsJSON == "" {
				r.TagsJSON = "[]"
			}
			if _, err := stmt.ExecContext(ctx,
				r.Registry, r.Key, r.Namespace, r.Path, r.NumericID, r.ProtocolID, r.DefaultPropertiesJSON,
				r.BlockStatesJSON, r.TagsJSON, r.Summary, r.MinecraftVersion, r.Source, string(r.AuthorityTier),
				r.SourceURL, r.License,
			); err != nil {
				return fmt.Errorf("db: upsert registry entry %q: %w", r.Key, err)
			}
		}
		return nil
	})
}

const apiSymbolUpsert = `INSERT INTO api_symbols (
    core, core_version, kind, package, owner, name, signature, return_type, parameters_json,
    doc_summary, doc_body, deprecated, deprecated_since, replacement, minecraft_version,
    source, authority_tier, source_url, license
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(minecraft_version, core, owner, name, signature) DO UPDATE SET
    core_version     = excluded.core_version,
    kind             = excluded.kind,
    package          = excluded.package,
    return_type      = excluded.return_type,
    parameters_json  = excluded.parameters_json,
    doc_summary      = excluded.doc_summary,
    doc_body         = excluded.doc_body,
    deprecated       = excluded.deprecated,
    deprecated_since = excluded.deprecated_since,
    replacement      = excluded.replacement,
    source           = excluded.source,
    authority_tier   = excluded.authority_tier,
    source_url       = excluded.source_url,
    license          = excluded.license`

// UpsertAPISymbol inserts or replaces one API symbol.
func (d *DB) UpsertAPISymbol(ctx context.Context, s schema.APISymbol) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	s.ApplyDefaults(meta)
	if s.AuthorityTier == "" {
		return fmt.Errorf("%w: api symbol %s", ErrMissingAuthorityTier, s.Signature)
	}
	if s.ParametersJSON == "" {
		s.ParametersJSON = "[]"
	}
	if s.Kind == "" {
		s.Kind = "method"
	}
	_, err = d.sql.ExecContext(ctx, apiSymbolUpsert,
		s.Core, s.CoreVersion, s.Kind, s.Package, s.Owner, s.Name, s.Signature, s.ReturnType,
		s.ParametersJSON, s.DocSummary, s.DocBody, boolToInt(s.Deprecated), s.DeprecatedSince,
		s.Replacement, s.MinecraftVersion, s.Source, string(s.AuthorityTier), s.SourceURL, s.License,
	)
	if err != nil {
		return fmt.Errorf("db: upsert api symbol %q: %w", s.Signature, err)
	}
	return nil
}

// UpsertAPISymbols inserts or replaces many API symbols inside one transaction.
func (d *DB) UpsertAPISymbols(ctx context.Context, symbols []schema.APISymbol) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	return d.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, apiSymbolUpsert)
		if err != nil {
			return fmt.Errorf("db: prepare api symbol upsert: %w", err)
		}
		defer stmt.Close()
		for _, s := range symbols {
			s.ApplyDefaults(meta)
			if s.AuthorityTier == "" {
				return fmt.Errorf("%w: api symbol %s", ErrMissingAuthorityTier, s.Signature)
			}
			if s.ParametersJSON == "" {
				s.ParametersJSON = "[]"
			}
			if s.Kind == "" {
				s.Kind = "method"
			}
			if _, err := stmt.ExecContext(ctx,
				s.Core, s.CoreVersion, s.Kind, s.Package, s.Owner, s.Name, s.Signature, s.ReturnType,
				s.ParametersJSON, s.DocSummary, s.DocBody, boolToInt(s.Deprecated), s.DeprecatedSince,
				s.Replacement, s.MinecraftVersion, s.Source, string(s.AuthorityTier), s.SourceURL, s.License,
			); err != nil {
				return fmt.Errorf("db: upsert api symbol %q: %w", s.Signature, err)
			}
		}
		return nil
	})
}

const wikiSectionUpsert = `INSERT INTO wiki_sections (
    page, section, anchor, ordinal, depth, content, line_count, summary,
    source_url, license, minecraft_version, source, authority_tier
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(minecraft_version, page, section) DO UPDATE SET
    anchor         = excluded.anchor,
    ordinal        = excluded.ordinal,
    depth          = excluded.depth,
    content        = excluded.content,
    line_count     = excluded.line_count,
    summary        = excluded.summary,
    source_url     = excluded.source_url,
    license        = excluded.license,
    source         = excluded.source,
    authority_tier = excluded.authority_tier`

// UpsertWikiSection inserts or replaces one wiki section.
func (d *DB) UpsertWikiSection(ctx context.Context, w schema.WikiSection) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	w.ApplyDefaults(meta)
	if w.AuthorityTier == "" {
		return fmt.Errorf("%w: wiki section %s", ErrMissingAuthorityTier, w.Page)
	}
	if w.License == "" {
		w.License = schema.LicenseWikiCCBYSA
	}
	_, err = d.sql.ExecContext(ctx, wikiSectionUpsert,
		w.Page, w.Section, w.Anchor, w.Ordinal, w.Depth, w.Content, w.LineCount, w.Summary,
		w.SourceURL, w.License, w.MinecraftVersion, w.Source, string(w.AuthorityTier),
	)
	if err != nil {
		return fmt.Errorf("db: upsert wiki section %q: %w", w.Page, err)
	}
	return nil
}

// UpsertWikiSections inserts or replaces many wiki sections inside one
// transaction.
func (d *DB) UpsertWikiSections(ctx context.Context, sections []schema.WikiSection) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	return d.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, wikiSectionUpsert)
		if err != nil {
			return fmt.Errorf("db: prepare wiki section upsert: %w", err)
		}
		defer stmt.Close()
		for _, w := range sections {
			w.ApplyDefaults(meta)
			if w.AuthorityTier == "" {
				return fmt.Errorf("%w: wiki section %s", ErrMissingAuthorityTier, w.Page)
			}
			if w.License == "" {
				w.License = schema.LicenseWikiCCBYSA
			}
			if _, err := stmt.ExecContext(ctx,
				w.Page, w.Section, w.Anchor, w.Ordinal, w.Depth, w.Content, w.LineCount, w.Summary,
				w.SourceURL, w.License, w.MinecraftVersion, w.Source, string(w.AuthorityTier),
			); err != nil {
				return fmt.Errorf("db: upsert wiki section %q: %w", w.Page, err)
			}
		}
		return nil
	})
}

const constraintUpsert = `INSERT INTO constraints (
    constraint_key, category, title, body, core, applies_to, since_version, until_version,
    severity, reference_url, minecraft_version, source, authority_tier
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(minecraft_version, constraint_key) DO UPDATE SET
    category       = excluded.category,
    title          = excluded.title,
    body           = excluded.body,
    core           = excluded.core,
    applies_to     = excluded.applies_to,
    since_version  = excluded.since_version,
    until_version  = excluded.until_version,
    severity       = excluded.severity,
    reference_url  = excluded.reference_url,
    source         = excluded.source,
    authority_tier = excluded.authority_tier`

// UpsertConstraint inserts or replaces one constraint rule.
func (d *DB) UpsertConstraint(ctx context.Context, c schema.ConstraintRule) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	c.ApplyDefaults(meta)
	if c.AuthorityTier == "" {
		return fmt.Errorf("%w: constraint %s", ErrMissingAuthorityTier, c.ConstraintKey)
	}
	if c.Severity == "" {
		c.Severity = "warning"
	}
	_, err = d.sql.ExecContext(ctx, constraintUpsert,
		c.ConstraintKey, c.Category, c.Title, c.Body, c.Core, c.AppliesTo, c.SinceVersion,
		c.UntilVersion, c.Severity, c.ReferenceURL, c.MinecraftVersion, c.Source, string(c.AuthorityTier),
	)
	if err != nil {
		return fmt.Errorf("db: upsert constraint %q: %w", c.ConstraintKey, err)
	}
	return nil
}

// UpsertConstraints inserts or replaces many constraint rules inside one
// transaction.
func (d *DB) UpsertConstraints(ctx context.Context, rules []schema.ConstraintRule) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	return d.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, constraintUpsert)
		if err != nil {
			return fmt.Errorf("db: prepare constraint upsert: %w", err)
		}
		defer stmt.Close()
		for _, c := range rules {
			c.ApplyDefaults(meta)
			if c.AuthorityTier == "" {
				return fmt.Errorf("%w: constraint %s", ErrMissingAuthorityTier, c.ConstraintKey)
			}
			if c.Severity == "" {
				c.Severity = "warning"
			}
			if _, err := stmt.ExecContext(ctx,
				c.ConstraintKey, c.Category, c.Title, c.Body, c.Core, c.AppliesTo, c.SinceVersion,
				c.UntilVersion, c.Severity, c.ReferenceURL, c.MinecraftVersion, c.Source, string(c.AuthorityTier),
			); err != nil {
				return fmt.Errorf("db: upsert constraint %q: %w", c.ConstraintKey, err)
			}
		}
		return nil
	})
}

const vanillaSourceUpsert = `INSERT INTO vanilla_src (
    class_name, package, member, member_kind, signature, descriptor, body, body_lines,
    obfuscated_name, source_file, line_start, line_end, minecraft_version, source,
    authority_tier, local_only
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(minecraft_version, class_name, member, descriptor) DO UPDATE SET
    package         = excluded.package,
    member_kind     = excluded.member_kind,
    signature       = excluded.signature,
    body            = excluded.body,
    body_lines      = excluded.body_lines,
    obfuscated_name = excluded.obfuscated_name,
    source_file     = excluded.source_file,
    line_start      = excluded.line_start,
    line_end        = excluded.line_end,
    source          = excluded.source,
    authority_tier  = excluded.authority_tier,
    local_only      = excluded.local_only`

// UpsertVanillaSource inserts or replaces one decompiled vanilla member. The
// row is always stored with local_only = 1.
func (d *DB) UpsertVanillaSource(ctx context.Context, v schema.VanillaSource) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	v.ApplyDefaults(meta)
	if v.AuthorityTier == "" {
		return fmt.Errorf("%w: vanilla source %s", ErrMissingAuthorityTier, v.ClassName)
	}
	if v.MemberKind == "" {
		v.MemberKind = "class"
	}
	_, err = d.sql.ExecContext(ctx, vanillaSourceUpsert,
		v.ClassName, v.Package, v.Member, v.MemberKind, v.Signature, v.Descriptor, v.Body, v.BodyLines,
		v.ObfuscatedName, v.SourceFile, v.LineStart, v.LineEnd, v.MinecraftVersion, v.Source,
		string(v.AuthorityTier), 1,
	)
	if err != nil {
		return fmt.Errorf("db: upsert vanilla source %q: %w", v.ClassName, err)
	}
	return nil
}

// UpsertVanillaSources inserts or replaces many vanilla source members inside
// one transaction. Every row is stored with local_only = 1.
func (d *DB) UpsertVanillaSources(ctx context.Context, members []schema.VanillaSource) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta, err := d.packDefaults(ctx)
	if err != nil {
		return err
	}
	return d.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, vanillaSourceUpsert)
		if err != nil {
			return fmt.Errorf("db: prepare vanilla source upsert: %w", err)
		}
		defer stmt.Close()
		for _, v := range members {
			v.ApplyDefaults(meta)
			if v.AuthorityTier == "" {
				return fmt.Errorf("%w: vanilla source %s", ErrMissingAuthorityTier, v.ClassName)
			}
			if v.MemberKind == "" {
				v.MemberKind = "class"
			}
			if _, err := stmt.ExecContext(ctx,
				v.ClassName, v.Package, v.Member, v.MemberKind, v.Signature, v.Descriptor, v.Body, v.BodyLines,
				v.ObfuscatedName, v.SourceFile, v.LineStart, v.LineEnd, v.MinecraftVersion, v.Source,
				string(v.AuthorityTier), 1,
			); err != nil {
				return fmt.Errorf("db: upsert vanilla source %q: %w", v.ClassName, err)
			}
		}
		return nil
	})
}
