package retrieval

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/ProjAnvil/kbcli/internal/index"
)

// textLanguage returns en/zh for text with a clear script signal. The empty
// language means "unknown"; callers must keep the original query in that case.
func textLanguage(text string) string {
	han, latin := 0, 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.IsLetter(r):
			latin++
		}
	}
	if han == 0 && latin == 0 {
		return ""
	}
	if han >= latin {
		return KBLanguageZh
	}
	return KBLanguageEn
}

// corpusLanguage infers the dominant language from indexed chunk bodies.
// It samples chunks so an existing index needs no rebuild and no new metadata.
func corpusLanguage(chunks []index.Chunk) string {
	votes := map[string]float64{}
	for i := range chunks {
		lang := chunkLanguage(chunks[i])
		switch lang {
		case KBLanguageEn, KBLanguageZh:
			votes[lang] += 1
		}
	}
	en, zh := votes[KBLanguageEn], votes[KBLanguageZh]
	if en == 0 && zh == 0 {
		return ""
	}
	if zh >= en {
		return KBLanguageZh
	}
	return KBLanguageEn
}

// chunkLanguage uses explicit metadata when present, otherwise classifies the
// chunk by dominant script. Chunk-level votes avoid long code samples and
// identifier-heavy files skewing the whole corpus toward English.
func chunkLanguage(chunk index.Chunk) string {
	for _, key := range []string{"language", "lang"} {
		if lang := strings.ToLower(strings.TrimSpace(chunk.Metadata[key])); lang != "" {
			switch {
			case lang == "zh", strings.HasPrefix(lang, "zh-"), lang == "cmn", strings.HasPrefix(lang, "cmn-"):
				return KBLanguageZh
			case lang == "en", strings.HasPrefix(lang, "en-"):
				return KBLanguageEn
			}
		}
	}
	text := chunk.Body
	if text == "" {
		text = chunk.Text
	}
	text = truncateRunes(text, 400)
	han, latin := 0, 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.IsLetter(r):
			latin++
		}
	}
	if han == 0 && latin == 0 {
		return ""
	}
	if han >= 3 && float64(han)/float64(han+latin) > 0.15 {
		return KBLanguageZh
	}
	if latin >= 10 {
		return KBLanguageEn
	}
	return ""
}

// errTranslationUnchanged is how translateQuery says the model gave the query
// back as it was: nothing was translated because nothing needed to be.
var errTranslationUnchanged = errors.New("retrieval: the query came back as it went")

// errNoTranslation is why translateQuery has nothing to offer although the
// query and the corpus are in different languages: the model answered with
// nothing usable, or nothing at all.
var errNoTranslation = errors.New("retrieval: the model returned no usable translation")

// translateQuery adapts a query for the lexical lane when query and corpus
// languages differ. Literals are never translated. Failure fails open.
//
// It returns the translated query, or "" and the error that prevented one: the
// model's own, errNoCompletion when there is no model, or errNoTranslation.
// "" and errTranslationUnchanged is no failure: the model found the query to
// be in the corpus language already.
func translateQuery(
	ctx context.Context,
	query string,
	from, to string,
	complete CompleteFunc,
) (string, error) {
	if complete == nil {
		return "", errNoCompletion
	}
	if from == "" || to == "" || from == to {
		return "", nil
	}
	target := "English"
	if to == KBLanguageZh {
		target = "Simplified Chinese"
	}
	system := "Translate the retrieval query into " + target + ". " +
		"Preserve product names, file paths, error codes, identifiers, version numbers and numbers verbatim. " +
		"Translate only natural-language concepts. Output only the translated query."
	out, err := callLLM(ctx, complete, system, query)
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", errNoTranslation
	}
	cleaned := strings.TrimSpace(out)
	cleaned = strings.Trim(cleaned, "\"'`“”‘’")
	if cleaned == "" {
		return "", errNoTranslation
	}
	if cleaned == query {
		return "", errTranslationUnchanged
	}
	if len([]rune(cleaned)) > 1000 {
		return "", errNoTranslation
	}
	return cleaned, nil
}
