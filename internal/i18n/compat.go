// Package i18n provides compatibility aliases for the root product.
// The implementation lives in github.com/ProjAnvil/kbcli/engine/i18n; these
// aliases keep the root product's import paths and types identical.
package i18n

import engineI18n "github.com/ProjAnvil/kbcli/engine/i18n"

const LangEn = engineI18n.LangEn
const LangZh = engineI18n.LangZh

type Lang = engineI18n.Lang

var Keys = engineI18n.Keys
var Parse = engineI18n.Parse
