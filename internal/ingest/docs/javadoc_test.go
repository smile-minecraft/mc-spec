package docs

import (
	"strings"
	"testing"
)

// modernJavadoc is a trimmed JDK 17+ Javadoc page, the layout Paper and Folia
// publish for their API references.
const modernJavadoc = `<!DOCTYPE html>
<html lang="en">
<head><title>RegionScheduler (Folia API)</title></head>
<body>
<main>
<div class="sub-title"><span class="package-label-in-type">Package</span>&nbsp;<a href="package-summary.html">io.papermc.paper.threadedregions.scheduler</a></div>
<h1 class="title" title="Interface RegionScheduler">Interface RegionScheduler</h1>
<div class="type-signature"><span class="modifiers">public interface </span><span class="element-name type-name-label">RegionScheduler</span></div>
<section class="class-description" id="class-description">
<div class="block">Schedules tasks on a region thread. A region is a group of chunks that is
owned by exactly one thread.</div>
</section>
<section class="detail" id="execute(org.bukkit.Location,java.lang.Runnable)">
<h3>execute</h3>
<div class="member-signature"><span class="modifiers">public abstract </span><span class="return-type">void</span>&nbsp;<span class="element-name">execute</span><span class="parameters">(<a href="../../org/bukkit/Location.html">Location</a> location, Runnable task)</span></div>
<div class="block">Runs the task on the region that owns the location.</div>
<dl class="notes">
<dt>Parameters:</dt>
<dd><code>location</code> - the location that selects the region</dd>
<dt>Throws:</dt>
<dd><code>IllegalArgumentException</code> - when the location is not owned</dd>
</dl>
</section>
<section class="detail" id="getScheduler()">
<h3>getScheduler</h3>
<div class="member-signature"><span class="modifiers">public abstract </span><span class="return-type">@NotNull BukkitScheduler</span>&nbsp;<span class="element-name">getScheduler</span>()</div>
<div class="deprecation-block"><span class="deprecated-label">Deprecated.</span> <div class="deprecation-comment">Use {@link RegionScheduler} instead.</div></div>
<div class="block">Gets the legacy scheduler of this plugin.</div>
</section>
</main>
</body>
</html>`

func parseJavadocFixture(t *testing.T, html string, module Module) []Symbol {
	t.Helper()
	symbols, err := ParseJavadoc(Source{
		Path:        "RegionScheduler.html",
		Module:      module,
		CoreVersion: "1.20.4",
		SourceURL:   "https://jd.papermc.io/folia/1.20.4/io/papermc/paper/threadedregions/scheduler/RegionScheduler.html",
		Content:     []byte(html),
	})
	if err != nil {
		t.Fatalf("ParseJavadoc: %v", err)
	}
	return symbols
}

func findSymbol(t *testing.T, symbols []Symbol, owner, name string) Symbol {
	t.Helper()
	for _, symbol := range symbols {
		if symbol.Owner == owner && symbol.Name == name {
			return symbol
		}
	}
	t.Fatalf("symbol %s#%s not found in %d parsed symbols", owner, name, len(symbols))
	return Symbol{}
}

func TestParseJavadocModernLayout(t *testing.T) {
	symbols := parseJavadocFixture(t, modernJavadoc, ModuleFolia)
	if len(symbols) != 3 {
		t.Fatalf("got %d symbols, want 3 (type + 2 members)", len(symbols))
	}

	typeSym := findSymbol(t, symbols, "RegionScheduler", "RegionScheduler")
	if typeSym.Kind != "interface" {
		t.Errorf("type kind = %q, want interface", typeSym.Kind)
	}
	if typeSym.Module != ModuleFolia {
		t.Errorf("type module = %q, want %q", typeSym.Module, ModuleFolia)
	}
	if typeSym.Package != "io.papermc.paper.threadedregions.scheduler" {
		t.Errorf("type package = %q", typeSym.Package)
	}
	if typeSym.Signature != "public interface RegionScheduler" {
		t.Errorf("type signature = %q", typeSym.Signature)
	}
	if typeSym.Summary != "Schedules tasks on a region thread." {
		t.Errorf("type summary = %q", typeSym.Summary)
	}
	if !strings.Contains(typeSym.Body, "owned by exactly one thread") {
		t.Errorf("type body lost the full description: %q", typeSym.Body)
	}
	if typeSym.Deprecated {
		t.Error("type must not be reported as deprecated")
	}

	execute := findSymbol(t, symbols, "RegionScheduler", "execute")
	if execute.Kind != "method" {
		t.Errorf("execute kind = %q, want method", execute.Kind)
	}
	if execute.ReturnType != "void" {
		t.Errorf("execute return type = %q, want void", execute.ReturnType)
	}
	if len(execute.Parameters) != 2 {
		t.Fatalf("execute parameters = %+v, want 2", execute.Parameters)
	}
	if execute.Parameters[0].Name != "location" || execute.Parameters[0].Type != "Location" {
		t.Errorf("execute parameter 0 = %+v", execute.Parameters[0])
	}
	if execute.Parameters[1].Name != "task" || execute.Parameters[1].Type != "Runnable" {
		t.Errorf("execute parameter 1 = %+v", execute.Parameters[1])
	}
	for _, want := range []string{
		"Runs the task on the region that owns the location.",
		"Parameters: location - the location that selects the region",
		"Throws: IllegalArgumentException - when the location is not owned",
	} {
		if !strings.Contains(execute.Body, want) {
			t.Errorf("execute body missing %q: %q", want, execute.Body)
		}
	}
	if execute.Summary != "Runs the task on the region that owns the location." {
		t.Errorf("execute summary = %q", execute.Summary)
	}

	getScheduler := findSymbol(t, symbols, "RegionScheduler", "getScheduler")
	if !getScheduler.Deprecated {
		t.Error("getScheduler must be reported as deprecated")
	}
	if getScheduler.Replacement != "RegionScheduler" {
		t.Errorf("getScheduler replacement = %q, want RegionScheduler", getScheduler.Replacement)
	}
	if getScheduler.ReturnType != "BukkitScheduler" {
		t.Errorf("getScheduler return type = %q, want BukkitScheduler", getScheduler.ReturnType)
	}
	if !strings.Contains(getScheduler.Body, "Deprecated. Use RegionScheduler instead.") {
		t.Errorf("getScheduler body lost the deprecation notice: %q", getScheduler.Body)
	}
}

// legacyJavadoc is a trimmed JDK 8 Javadoc page: the layout older Adventure and
// Paper releases were published with.
const legacyJavadoc = `<html>
<body>
<h2 title="Class BukkitScheduler" class="title">Class BukkitScheduler</h2>
<div class="subTitle">Package org.bukkit.scheduler</div>
<pre>public class BukkitScheduler</pre>
<div class="block">Represents a scheduler that runs tasks on the main thread.</div>
<div class="deprecationBlock"><span class="deprecatedLabel">Deprecated, for removal: This API element is subject to removal in a future version.</span>
<div class="deprecationComment">Use {@link RegionScheduler} instead. See the migration guide.</div>
</div>
<ul class="blockList">
<li class="blockList"><a name="method.detail"></a>
<h3>Method Detail</h3>
<ul class="blockList">
<li class="blockListLast">
<h4>runTaskTimer</h4>
<pre>public&#160;@NotNull BukkitTask&#160;runTaskTimer(@NotNull Plugin plugin, @NotNull Runnable task, long delay, long period)</pre>
<div class="block">Schedules a repeating task on the main thread.</div>
</li>
</ul>
</li>
</ul>
</body>
</html>`

func TestParseJavadocLegacyLayout(t *testing.T) {
	symbols := parseJavadocFixture(t, legacyJavadoc, ModulePaper)
	if len(symbols) != 2 {
		t.Fatalf("got %d symbols, want 2 (type + 1 member)", len(symbols))
	}

	typeSym := findSymbol(t, symbols, "BukkitScheduler", "BukkitScheduler")
	if typeSym.Kind != "class" {
		t.Errorf("type kind = %q, want class", typeSym.Kind)
	}
	if typeSym.Package != "org.bukkit.scheduler" {
		t.Errorf("type package = %q", typeSym.Package)
	}
	if !typeSym.Deprecated {
		t.Error("type must be reported as deprecated")
	}
	if !typeSym.ForRemoval {
		t.Error("type must keep the for removal marker")
	}
	if typeSym.Replacement != "RegionScheduler" {
		t.Errorf("type replacement = %q, want RegionScheduler", typeSym.Replacement)
	}
	if !strings.Contains(typeSym.Body, "for removal") {
		t.Errorf("type body lost the for removal marker: %q", typeSym.Body)
	}

	member := findSymbol(t, symbols, "BukkitScheduler", "runTaskTimer")
	if member.Kind != "method" {
		t.Errorf("member kind = %q, want method", member.Kind)
	}
	if member.ReturnType != "BukkitTask" {
		t.Errorf("member return type = %q, want BukkitTask", member.ReturnType)
	}
	if len(member.Parameters) != 4 {
		t.Fatalf("member parameters = %+v, want 4", member.Parameters)
	}
	wantNames := []string{"plugin", "task", "delay", "period"}
	for i, want := range wantNames {
		if member.Parameters[i].Name != want {
			t.Errorf("parameter %d name = %q, want %q", i, member.Parameters[i].Name, want)
		}
	}
	if member.Parameters[2].Type != "long" {
		t.Errorf("parameter 2 type = %q, want long", member.Parameters[2].Type)
	}
	if member.Deprecated {
		t.Error("member must not inherit the class deprecation")
	}
	if member.Body != "Schedules a repeating task on the main thread." {
		t.Errorf("member body = %q", member.Body)
	}
}

func TestParseJavadocSkipsPackageSummary(t *testing.T) {
	symbols, err := ParseJavadoc(Source{
		Path:    "package-summary.html",
		Module:  ModulePaper,
		Content: []byte(`<html><body><h1 class="title">Package org.bukkit</h1><table class="typeSummary"></table></body></html>`),
	})
	if err != nil {
		t.Fatalf("ParseJavadoc: %v", err)
	}
	if len(symbols) != 0 {
		t.Fatalf("got %d symbols, want none", len(symbols))
	}
}

func TestParseJavadocDeprecatedSinceAttribute(t *testing.T) {
	page := `<html><body>
<div class="sub-title">Package org.bukkit</div>
<pre>public class LegacyScheduler</pre>
<div class="block">Legacy scheduler.</div>
<ul class="blockList"><li class="blockListLast">
<h4>run</h4>
<pre>@Deprecated(since="1.20.4") public void run()</pre>
<div class="block">Runs the task.</div>
</li></ul>
</body></html>`
	symbols := parseJavadocFixture(t, page, ModulePaper)
	member := findSymbol(t, symbols, "LegacyScheduler", "run")
	if !member.Deprecated {
		t.Error("member with @Deprecated in the signature must be deprecated")
	}
	if member.DeprecatedSince != "1.20.4" {
		t.Errorf("deprecated since = %q, want 1.20.4", member.DeprecatedSince)
	}
	if !strings.HasSuffix(member.Signature, "public void run()") {
		t.Errorf("signature = %q, want it to keep the declaration", member.Signature)
	}
	if member.ReturnType != "void" {
		t.Errorf("return type = %q, want void", member.ReturnType)
	}
}
