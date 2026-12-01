package index

import "testing"

// These assertions moved here with corpusLanguage: the language of a corpus
// is computed once on the immutable revision, never on a search.

func TestCorpusLanguageFromChunks(t *testing.T) {
	chunks := []Chunk{
		{Body: "retry policy timeout"},
		{Body: "重试策略 超时 退避 指数退避 最大重试次数 业务异常 技术异常 幂等校验"},
		{Body: "重试次数 和 指数退避 熔断降级 人工处理 告警通知 失败队列 补偿事务"},
		{Body: "retry limit"},
	}
	if got := NewRevision(chunks).CorpusLanguage(); got != "zh" {
		t.Fatalf("corpus language = %q, want zh", got)
	}
}

func TestCorpusLanguageUsesChunkMetadata(t *testing.T) {
	chunks := []Chunk{
		{Metadata: map[string]string{"language": "en-US"}, Body: "系统设计面试"},
		{Metadata: map[string]string{"lang": "en"}, Body: "系统设计面试"},
		{Body: "重试策略 超时 退避 指数退避 最大重试次数 业务异常 技术异常 幂等校验"},
	}
	if got := NewRevision(chunks).CorpusLanguage(); got != "en" {
		t.Fatalf("corpus language = %q, want metadata override en", got)
	}
}
