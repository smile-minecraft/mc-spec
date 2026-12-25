// Package wiki implements the minecraft.wiki ETL pipeline for the wiki
// knowledge pack.
//
// The pipeline has four stages:
//
//	MediaWiki XML dump  ─┐
//	                     ├─▶ wikitext cleaning ─▶ section chunking ─▶ SQLite pack
//	MediaWiki API       ─┘
//
// Dumps are parsed as a stream so that a multi-gigabyte dump never has to be
// held in memory, while the API client is used for incremental refreshes of a
// handful of pages. Both feeds produce the same Page value.
//
// The cleaner is opinionated: it keeps Java Edition mechanics, formulas,
// technical tables and code samples, and it drops everything that would waste
// tokens or teach a wrong rule. Concretely it removes Bedrock Edition only
// statements and sections, Trivia, Gallery, History, Issues, References,
// External links and Navigation sections, galleries, references and navigation
// templates.
//
// Every produced record carries the source page name, the section path, the
// source URL and the CC BY-SA 3.0 attribution required by minecraft.wiki.
package wiki
