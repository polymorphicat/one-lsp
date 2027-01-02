package server

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/lexical"
)

// Accept bare identifiers only. Quoted, raw, and sigil-prefixed spellings
// require per-site escaping which a uniform replacement cannot provide.
// Go uses go/token and go/types in its own rename implementation.
const ecmaKeywords = "await break case catch class const continue debugger default delete do else enum export extends false finally for function if implements import in instanceof interface let new null package private protected public return static super switch this throw true try typeof var void while with yield"
const cKeywords = "alignas alignof auto bool break case char const constexpr continue default do double else enum extern false float for goto if inline int long nullptr register restrict return short signed sizeof static static_assert struct switch thread_local true typedef typeof typeof_unqual union unsigned void volatile while _Alignas _Alignof _Atomic _BitInt _Bool _Complex _Decimal128 _Decimal32 _Decimal64 _Generic _Imaginary _Noreturn _Static_assert _Thread_local"

const groovyKeywords = "_ abstract as assert boolean break byte case catch char class const continue def default do double else enum extends false final finally float for goto if implements import in instanceof int interface long native new null package private protected public return short static strictfp super switch synchronized this throw throws trait transient true try var void volatile while yield"

var reservedNames = map[string]string{
	"dart":        "_ assert await break case catch class const continue default do else enum extends false final finally for if in is new null rethrow return super switch this throw true try var void while with yield",
	"typescript":  ecmaKeywords,
	"javascript":  ecmaKeywords,
	"c":           cKeywords,
	"cpp":         cKeywords + " and and_eq asm bitand bitor catch char8_t char16_t char32_t class compl concept consteval constinit const_cast co_await co_return co_yield decltype delete dynamic_cast explicit export friend mutable namespace new noexcept not not_eq operator or or_eq private protected public reinterpret_cast requires static_cast template this throw try typeid typename using virtual wchar_t xor xor_eq",
	"java":        "_ abstract assert boolean break byte case catch char class const continue default do double else enum extends false final finally float for goto if implements import instanceof int interface long native new null package private protected public return short static strictfp super switch synchronized this throw throws transient true try void volatile while",
	"kotlin":      "_ as break class continue do else false for fun if in interface is null object package return super this throw true try typealias typeof val var when while",
	"groovy":      groovyKeywords,
	"gradle":      groovyKeywords,
	"scala":       "_ abstract case catch class def do else enum export extends false final finally for forSome given if implicit import lazy match new null object override package private protected return sealed super then this throw trait true try type val var while with yield",
	"python":      "False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield",
	"csharp":      "abstract as base bool break byte case catch char checked class const continue decimal default delegate do double else enum event explicit extern false finally fixed float for foreach goto if implicit in int interface internal is lock long namespace new null object operator out override params private protected public readonly ref return sbyte sealed short sizeof stackalloc static string struct switch this throw true try typeof uint ulong unchecked unsafe ushort using virtual void volatile while",
	"rust":        "_ abstract as async await become box break const continue crate do dyn else enum extern false final fn for gen if impl in let loop macro match mod move mut override priv pub ref return self Self static struct super trait true try type typeof union unsafe unsized use virtual where while yield",
	"php":         "__halt_compiler abstract and array as break callable case catch class clone const continue declare default die do echo else elseif empty enddeclare endfor endforeach endif endswitch endwhile enum eval exit extends false final finally fn for foreach function global goto if implements include include_once instanceof insteadof interface isset list match namespace new null or print private protected public readonly require require_once return static switch this throw trait true try unset use var while xor yield",
	"zig":         "_ addrspace align allowzero and anyframe anytype asm async await break callconv catch comptime const continue defer else enum errdefer error export extern fn for if inline noalias nosuspend noinline opaque or orelse packed pub resume return linksection struct suspend switch test threadlocal try union unreachable usingnamespace var volatile while true false null undefined void bool noreturn type anyerror usize isize comptime_float comptime_int",
	"lua":         "and break do else elseif end false for function goto if in local nil not or repeat return then true until while",
	"shellscript": "if then else elif fi case esac for select while until do done in function time coproc",
	// Export-only providers also require a reparse and verified bindings.
	"ruby":       "BEGIN END alias and begin break case class def defined do else elsif end ensure false for if in module next nil not or redo rescue retry return self super then true undef unless until when while yield __FILE__ __LINE__ __ENCODING__ initialize new method_missing",
	"r":          "if else repeat while function for in next break TRUE FALSE NULL Inf NaN NA NA_integer_ NA_real_ NA_complex_ NA_character_ source library require",
	"swift":      "associatedtype class deinit enum extension fileprivate func import init inout internal let open operator private precedencegroup protocol public rethrows static struct subscript typealias var break case catch continue default defer do else fallthrough for guard if in repeat return switch throw where while as Any false is nil self Self super throws true try async await some any actor macro borrowing consuming nonisolated package",
	"powershell": "begin break catch class clean continue data define do dynamicparam else elseif end enum exit filter finally for foreach from function if in param process return switch throw trap try until using var while workflow",
	"perl":       "and cmp continue CORE default do else elsif eq eval for foreach format ge given goto grep gt if last le local lt map my ne next no not or our package print redo require return say sort state sub unless until use when while xor BEGIN END CHECK INIT UNITCHECK AUTOLOAD DESTROY",
	"elixir":     "after and catch do else end false fn in nil not or rescue true when def defp defmodule defmacro alias case cond for if import quote receive require try unless unquote use with",
	"haskell":    "as case class data default deriving do else family forall foreign hiding if import in infix infixl infixr instance let mdo module newtype of pattern qualified rec role then type where abs acos acosh all and any asin asinh atan atan2 atanh break ceiling compare concat concatMap const cos cosh curry cycle decodeFloat div divMod drop dropWhile either elem encodeFloat enumFrom enumFromThen enumFromThenTo enumFromTo error even exp exponent fail filter flip floatDigits floatRadix floatRange floor fmap foldl foldr foldl1 foldr1 fromEnum fromInteger fromIntegral fromRational fst gcd getChar getContents getLine head id init interact ioError isDenormalized isIEEE isInfinite isNaN isNegativeZero iterate last lcm length lex lines log logBase lookup map mapM mapM_ max maxBound maximum maybe min minBound minimum mod negate not notElem null odd or otherwise pi pred print product properFraction pure putChar putStr putStrLn quot quotRem read readFile readIO readLn reads realToFrac recip rem repeat replicate return reverse round scaleFloat scanl scanl1 scanr scanr1 seq sequence sequence_ show shows sin sinh snd span splitAt sqrt subtract succ sum tail take takeWhile tan tanh toEnum toInteger toRational truncate uncurry undefined unlines until unwords unzip unzip3 userError words writeFile zip zip3 zipWith zipWith3",
	"julia":      "abstract baremodule begin break catch const continue do else elseif end export false finally for function global if import in let local macro module mutable primitive public quote return struct true try type using where while",
	"clojure":    "def defn defmacro do fn if let loop new nil ns quote recur set throw try var catch finally true false import require deftype",
	"sql":        "add all alter analyze and any as asc authorization begin between bigint binary boolean both by case cast char check collate column commit constraint create cross current cursor database date default delete desc distinct do drop else end escape except execute exists false fetch first float for foreign from full function grant group having if in index inner insert int integer intersect into is join key left like limit materialized merge natural next not null offset on only or order outer over partition primary procedure recursive references rename returning revoke right row rows schema select set table then time timestamp to transaction true truncate union unique update user using values varchar view when where window with",
}

func validRenameName(lang, name string) bool {
	if lexical.ExportRenameOnly(lang) {
		if !lexical.BareExportName(lang, name) {
			return false
		}
		if lang == "sql" || lang == "powershell" {
			name = strings.ToLower(name)
		}
		words, ok := reservedNames[lang]
		return ok && !strings.Contains(" "+words+" ", " "+name+" ")
	}

	keywords, supported := reservedNames[lang]
	if !supported || name == "" || !utf8.ValidString(name) {
		return false
	}
	for i, r := range name {
		if r == '$' && (lang == "dart" || lang == "java" || lang == "typescript" || lang == "javascript") {
			continue
		}
		if (lang == "shellscript" || lang == "zig" || lang == "lua") && r > unicode.MaxASCII {
			return false
		}
		if r != '_' && !unicode.IsLetter(r) && !(i > 0 && unicode.IsDigit(r)) {
			return false
		}
	}
	if lang == "php" {
		name = strings.ToLower(name)
	}
	return !strings.Contains(" "+keywords+" ", " "+name+" ")
}
