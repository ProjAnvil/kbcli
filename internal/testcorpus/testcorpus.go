// Package testcorpus holds the fixed input of every performance benchmark in
// this repository.
//
// The corpus is 2,124 chunks shaped like the ones internal/ingest produces,
// spread over 59 Markdown sources that alternate between Chinese and
// English, with bodies of at least 600 bytes. Integer arithmetic on a seed
// builds it: no map iteration, no clock read, no locale, so it is the same on
// every machine and in every phase. Its test pins a digest, so a change to
// the generator cannot silently change what a later phase measures against
// the phase 0 numbers in docs/perf/baselines.md.
//
// The package also keeps the "pro" benchmarks away from the network
// (RequireModelRoot).
package testcorpus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/internal/embed"
	"github.com/ProjAnvil/kbcli/internal/index"
)

const (
	// Seed is the seed every benchmark passes, so all of them measure the
	// same bytes.
	Seed int64 = 20261125
	// ChunkCount is how many chunks the corpus holds.
	ChunkCount = 2124
	// DocumentCount is how many source documents the chunks come from.
	DocumentCount = 59
	// BodyBytes is the byte length a chunk body grows to before the
	// generator stops, so no body is shorter than this.
	BodyBytes = 600
	// Root is the knowledge-base root recorded in an index built from the
	// corpus. It is a label only: nothing reads the path.
	Root = "/kbcli/perf/corpus"

	// chunksPerDocument is ChunkCount / DocumentCount.
	chunksPerDocument = ChunkCount / DocumentCount

	// ModelRootEnv names the variable that points the pro benchmarks at a
	// cache root that already holds the neural model. Empty means skip.
	ModelRootEnv = "KBCLI_BENCH_MODEL_ROOT"
	// proSkipReason is what every pro benchmark says when ModelRootEnv is empty.
	proSkipReason = "set KBCLI_BENCH_MODEL_ROOT to the model cache root"
)

// Document is one source file's share of the corpus.
type Document struct {
	// Source is the path relative to Root, slash-separated.
	Source string
	// Title is the file name without its extension.
	Title string
	// Chunks are the document's chunks in build order.
	Chunks []index.Chunk
	// State is the file state a build records for the document.
	State index.FileState
}

// Documents builds the corpus for seed: DocumentCount documents in build
// order and ChunkCount chunks in all. The result depends on seed alone.
func Documents(seed int64) []Document {
	rng := &splitmix64{state: uint64(seed)}
	docs := make([]Document, 0, DocumentCount)
	for d := 0; d < DocumentCount; d++ {
		area := areas[d%len(areas)]
		// Consecutive documents are in different languages, so both are
		// spread over the whole corpus instead of forming two blocks.
		lang := languages[d%len(languages)]
		doc := Document{
			Source: fmt.Sprintf("docs/%s/%02d-%s.md", area.slug, d+1, area.slug),
			Title:  fmt.Sprintf("%02d-%s", d+1, area.slug),
			Chunks: make([]index.Chunk, 0, chunksPerDocument),
		}
		for i := 0; i < chunksPerDocument; i++ {
			text := body(rng, lang)
			heading := area.name(lang) + " > " + section(lang, i)
			doc.Chunks = append(doc.Chunks, index.Chunk{
				ID:      chunkID(doc.Source, i),
				Text:    doc.Title + "\n" + heading + "\n" + text,
				Body:    text,
				Source:  doc.Source,
				Title:   doc.Title,
				Heading: heading,
				Ordinal: i,
			})
		}
		doc.State = fileState(doc)
		docs = append(docs, doc)
	}
	return docs
}

// Chunks returns every chunk of the corpus in build order.
func Chunks(seed int64) []index.Chunk {
	out := make([]index.Chunk, 0, ChunkCount)
	for _, doc := range Documents(seed) {
		out = append(out, doc.Chunks...)
	}
	return out
}

// AddTo lays the corpus into st the way a build does: one Add per document,
// then the document's file state.
func AddTo(st index.Store, seed int64) error {
	for _, doc := range Documents(seed) {
		if err := st.Add(doc.Chunks); err != nil {
			return fmt.Errorf("testcorpus: add %s: %w", doc.Source, err)
		}
		st.SetSource(doc.State)
	}
	return nil
}

// Queries returns the questions the search benchmarks ask, in turn, so one
// op is one search and a run covers both languages of the corpus.
func Queries() []string {
	return []string{
		"how does an update reuse the token vectors",
		"when is the index file rewritten during a rebuild",
		"增量更新什么时候复用词元向量",
		"全量重建期间索引文件什么时候被重写",
	}
}

// modelFiles are the files rembed fetches for the default model. A cache
// root that lacks any of them is not a local copy of the model.
var modelFiles = [...]string{
	"config.json",
	"tokenizer_config.json",
	"sentencepiece.bpe.model",
	"1_Pooling/config.json",
	"modules.json",
	"model.safetensors",
}

// RequireModelRoot gates a pro benchmark on a local copy of the neural model
// and returns the cache root that holds it.
//
// tb is skipped when ModelRootEnv is empty. It is skipped again when any
// file of the model is missing under it: without that guard embed.New would
// look in the user cache and download from the Hugging Face Hub, and a
// benchmark must never touch the network. Otherwise REMBED_CACHE, the
// variable embed.New reads, is set to the root for the rest of the benchmark.
func RequireModelRoot(tb testing.TB) string {
	tb.Helper()
	root := os.Getenv(ModelRootEnv)
	if root == "" {
		tb.Skip(proSkipReason)
	}
	dir := filepath.Join(root, strings.ReplaceAll(embed.DefaultRembedRef, "/", "--"))
	for _, name := range modelFiles {
		path := filepath.Join(dir, name)
		fi, err := os.Stat(path)
		if err != nil || !fi.Mode().IsRegular() {
			tb.Skipf("model absent: %s: %v", path, err)
		}
	}
	tb.Setenv("REMBED_CACHE", root)
	return root
}

// language selects the grammar a document is written in.
type language int

const (
	langChinese language = iota
	langEnglish
)

// languages alternates from the first document on: Chinese, English, ...
var languages = []language{langChinese, langEnglish}

// area is one subject folder of the corpus.
type area struct {
	slug string
	zh   string
	en   string
}

func (a area) name(lang language) string {
	if lang == langChinese {
		return a.zh
	}
	return a.en
}

var areas = []area{
	{slug: "indexing", zh: "索引", en: "Indexing"},
	{slug: "retrieval", zh: "检索", en: "Retrieval"},
	{slug: "reranking", zh: "重排", en: "Reranking"},
	{slug: "models", zh: "模型", en: "Models"},
	{slug: "updates", zh: "更新", en: "Updates"},
	{slug: "profiles", zh: "档位", en: "Profiles"},
}

// The second-level heading of a chunk: a document of 36 chunks has three
// sections of twelve.
var (
	enSections = [3]string{"Overview", "How it works", "Limits"}
	zhSections = [3]string{"概述", "工作原理", "限制"}
)

func section(lang language, ordinal int) string {
	table := &zhSections
	if lang == langEnglish {
		table = &enSections
	}
	return table[ordinal*len(table)/chunksPerDocument]
}

// A sentence is four drawn words in the language's own order: subject, verb,
// object and a condition for English; the condition first for Chinese.
var (
	enSubjects = []string{
		"The index", "The retriever", "The hash embedder", "The neural embedder",
		"The reranker", "The sparse lane", "The vector lane", "An update",
		"A rebuild", "The status check", "The engine", "The agent",
	}
	enVerbs = []string{
		"reuses", "rebuilds", "caches", "drops", "merges", "scans",
		"rewrites", "skips", "records", "compares", "loads", "publishes",
	}
	enObjects = []string{
		"the token vectors", "the sparse postings", "the index file", "the chunk bodies",
		"the embedder version", "the build signature", "the candidate list", "the source hashes",
		"the query prefix", "the worker cap", "the published revision", "the settings catalog",
	}
	enTails = []string{
		"when a source changes", "at query time", "during a full rebuild", "once per engine",
		"before the swap", "after the rename", "without opening a file", "under the strict policy",
		"for every knowledge base", "while a search runs", "on the first run", "in the lite profile",
	}
	zhSubjects = []string{
		"索引", "检索器", "哈希嵌入器", "神经嵌入器",
		"重排器", "稀疏检索通道", "向量检索通道", "增量更新",
		"全量重建", "状态检查", "引擎", "智能体",
	}
	zhVerbs = []string{
		"复用", "重建", "缓存", "丢弃", "合并", "扫描",
		"改写", "跳过", "记录", "比较", "加载", "发布",
	}
	zhObjects = []string{
		"词元向量", "倒排表", "索引文件", "分块正文",
		"嵌入器版本", "构建签名", "候选列表", "源文件哈希",
		"查询前缀", "工作协程上限", "已发布版本", "设置目录",
	}
	zhTails = []string{
		"当源文件变化时", "在查询时", "在全量重建期间", "每个引擎一次",
		"在切换之前", "在重命名之后", "不打开任何文件", "在严格策略下",
		"对每个知识库", "在搜索运行时", "首次运行时", "在 lite 档位下",
	}
)

func sentence(rng *splitmix64, lang language) string {
	if lang == langChinese {
		return rng.pick(zhTails) + "，" + rng.pick(zhSubjects) + rng.pick(zhVerbs) + rng.pick(zhObjects) + "。"
	}
	return rng.pick(enSubjects) + " " + rng.pick(enVerbs) + " " + rng.pick(enObjects) + " " + rng.pick(enTails) + "."
}

// body grows a chunk body sentence by sentence until it reaches BodyBytes,
// so it ends between BodyBytes and one sentence more. Three sentences form a
// line; lines are separated by a newline, sentences by a space in English.
func body(rng *splitmix64, lang language) string {
	var b strings.Builder
	for i := 0; b.Len() < BodyBytes; i++ {
		if i > 0 {
			switch {
			case i%3 == 0:
				b.WriteByte('\n')
			case lang == langEnglish:
				b.WriteByte(' ')
			}
		}
		b.WriteString(sentence(rng, lang))
	}
	return b.String()
}

// chunkID is the identity internal/ingest gives a chunk: the first sixteen
// hex characters of sha256(source + "\x00" + ordinal).
func chunkID(source string, ordinal int) string {
	sum := sha256.Sum256([]byte(source + "\x00" + strconv.Itoa(ordinal)))
	return hex.EncodeToString(sum[:])[:16]
}

// fileState is what a build records for a document. The modification time is
// a fixed instant, 2026-11-25 UTC, in the unit internal/ingest stores it.
func fileState(doc Document) index.FileState {
	h := sha256.New()
	size := int64(0)
	for _, c := range doc.Chunks {
		// The source text of one chunk: a heading line, then its body.
		size += int64(len(c.Heading) + 1 + len(c.Body) + 1)
		_, _ = h.Write([]byte(c.Heading + "\x00" + c.Body + "\x00"))
	}
	return index.FileState{
		Path:    doc.Source,
		Size:    size,
		ModTime: time.Date(2026, time.November, 25, 0, 0, 0, 0, time.UTC).UnixNano(),
		SHA256:  hex.EncodeToString(h.Sum(nil)),
		Chunks:  len(doc.Chunks),
	}
}

// splitmix64 is a counter-based generator whose output depends on nothing but
// its state, which is all the corpus needs from a random source.
type splitmix64 struct{ state uint64 }

func (r *splitmix64) next() uint64 {
	r.state += 0x9E3779B97F4A7C15
	z := r.state
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

// pick draws one element of pool.
func (r *splitmix64) pick(pool []string) string {
	return pool[r.next()%uint64(len(pool))]
}
