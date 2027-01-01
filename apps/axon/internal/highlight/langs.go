package highlight

const (
	cLike    = fCall | fCapConst
	oopLike  = cLike | fCapType
	jsFlags  = oopLike | fRegex | fDollarID | fAt
	cppWords = "alignas alignof and asm auto bitand bitor break case catch class compl concept const consteval constexpr constinit const_cast continue co_await co_return co_yield decltype default delete do dynamic_cast else enum explicit export extern for friend goto if inline mutable namespace new noexcept not operator or private protected public register reinterpret_cast requires return sizeof static static_assert static_cast struct switch template this thread_local throw try typedef typeid typename union using virtual volatile while xor" // #nosec G101 -- C++ keyword list, not a credential
)

var golang = Lang{
	line: "//", block: "/* */", quotes: "\"'`", multi: "`", noEsc: "`",
	kw:    "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var",
	ty:    "bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr any comparable",
	cn:    "true false nil iota",
	defFn: "func", defTy: "type", flags: fCall,
}

var rust = Lang{
	line: "//", block: "/* */", nest: true, quotes: "\"'", multi: "\"",
	kw:    "as async await break const continue crate dyn else enum extern fn for if impl in let loop match mod move mut pub ref return self static struct super trait type unsafe use where while union",
	ty:    "bool char f32 f64 i8 i16 i32 i64 i128 isize str u8 u16 u32 u64 u128 usize String Vec Option Result Box Self Rc Arc HashMap HashSet",
	cn:    "true false None Some Ok Err",
	defFn: "fn", defTy: "struct enum trait type union mod",
	flags: oopLike | fLifetime | fMacro | fRustAttr | fRustRaw | fPrefix,
}

const jsKeywords = "async await break case catch class const continue debugger default delete do else export extends finally for from function if import in instanceof let new of return static super switch this throw try typeof var void while with yield get set"

var javascript = Lang{
	line: "//", block: "/* */", quotes: "\"'`", multi: "`",
	kw: jsKeywords, ty: "Array Boolean Date Error Map Number Object Promise RegExp Set String Symbol",
	cn:    "true false null undefined NaN Infinity",
	defFn: "function", defTy: "class", flags: jsFlags,
}

var typescript = Lang{
	line: "//", block: "/* */", quotes: "\"'`", multi: "`",
	kw:    jsKeywords + " abstract as declare enum implements interface keyof namespace override private protected public readonly satisfies type is infer module",
	ty:    "any bigint boolean never number object string symbol unknown void Array Map Promise Record Set Partial Readonly",
	cn:    "true false null undefined NaN Infinity",
	defFn: "function", defTy: "class interface enum type namespace", flags: jsFlags,
}

var python = Lang{
	line: "#", quotes: "\"'", triple: "\"'",
	kw:    "and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield match case",
	ty:    "int str float bool list dict set tuple bytes object type complex frozenset bytearray range",
	cn:    "True False None self cls",
	defFn: "def", defTy: "class", flags: oopLike | fAt | fPrefix,
}

var swift = Lang{
	line: "//", block: "/* */", nest: true, quotes: "\"", triple: "\"",
	kw:    "actor as associatedtype async await break case catch class continue default defer deinit do else enum extension fallthrough fileprivate for func guard if import in init inout internal is let nil open operator override private protocol public repeat rethrows return static struct subscript super switch throw throws try typealias var where while",
	ty:    "Any AnyObject Array Bool Character Dictionary Double Float Int Int8 Int16 Int32 Int64 Optional Set String UInt Void Self",
	cn:    "true false nil self",
	defFn: "func", defTy: "class struct enum protocol extension actor typealias", flags: oopLike | fAt | fPreproc,
}

var kotlin = Lang{
	line: "//", block: "/* */", nest: true, quotes: "\"'", triple: "\"",
	kw:    "abstract annotation as break by catch class companion const constructor continue crossinline data do else enum expect external final finally for fun get if import in infix init inline inner interface internal is lateinit noinline object open operator out override package private protected public reified return sealed set super suspend this throw try typealias val var vararg when where while",
	ty:    "Any Boolean Byte Char Double Float Int List Long Map Nothing Set Short String Unit Array",
	cn:    "true false null",
	defFn: "fun", defTy: "class interface object typealias", flags: oopLike | fAt,
}

var java = Lang{
	line: "//", block: "/* */", quotes: "\"'", triple: "\"",
	kw:    "abstract assert break case catch class continue default do else enum extends final finally for if implements import instanceof interface native new package private protected public return static strictfp super switch synchronized this throw throws transient try var void volatile while record sealed permits yield",
	ty:    "boolean byte char double float int long short String Object Integer Long Double Boolean List Map Set",
	cn:    "true false null",
	defTy: "class interface enum record", flags: oopLike | fAt,
}

var clang = Lang{
	line: "//", block: "/* */", quotes: "\"'",
	kw:    "auto break case const continue default do else enum extern for goto if inline register restrict return sizeof static struct switch typedef union volatile while _Alignas _Atomic _Noreturn",
	ty:    "bool char double float int long short signed size_t unsigned void int8_t int16_t int32_t int64_t uint8_t uint16_t uint32_t uint64_t FILE ssize_t ptrdiff_t uintptr_t",
	cn:    "NULL true false EOF",
	defTy: "struct enum union", flags: cLike | fPreproc,
}

var cpp = Lang{
	line: "//", block: "/* */", quotes: "\"'", triple: "",
	kw:    cppWords,
	ty:    "bool char char8_t char16_t char32_t double float int long short signed unsigned void wchar_t size_t string vector map set unique_ptr shared_ptr optional auto",
	cn:    "NULL nullptr true false",
	defTy: "class struct enum union namespace", flags: oopLike | fPreproc,
}

var csharp = Lang{
	line: "//", block: "/* */", quotes: "\"'", triple: "\"",
	kw:    "abstract as async await base break case catch checked class const continue default delegate do else enum event explicit extern finally fixed for foreach goto if implicit in interface internal is lock namespace new operator out override params private protected public readonly ref return sealed sizeof stackalloc static struct switch this throw try typeof unchecked unsafe using virtual void volatile while var get set init record yield where when with required",
	ty:    "bool byte char decimal double float int long object sbyte short string uint ulong ushort dynamic String Task List Dictionary",
	cn:    "true false null",
	defTy: "class struct interface enum record namespace", flags: oopLike | fCSharp | fPreproc,
}

var ruby = Lang{
	line: "#", block: "=begin =end", quotes: "\"'`", multi: "",
	kw:    "alias and begin break case class def defined? do else elsif end ensure for if in module next not or redo rescue retry return self super then undef unless until when while yield require require_relative include extend attr_reader attr_writer attr_accessor private protected public raise lambda proc puts print loop",
	cn:    "true false nil",
	defFn: "def", defTy: "class module", flags: oopLike | fRuby,
}

var shell = Lang{
	line: "#", quotes: "\"'`", multi: "'", noEsc: "'",
	kw:    "if then else elif fi for while until do done case esac in function select time return exit break continue local export readonly declare typeset unset alias source set shift trap eval exec end switch and or not begin",
	cn:    "true false",
	flags: fShell | fHashStart,
}

var json = Lang{
	line: "//", block: "/* */", quotes: "\"",
	cn: "true false null", flags: fKeyColon,
}

var yaml = Lang{
	line: "#", quotes: "\"'", dbl: "'", noEsc: "'",
	cn: "true false null yes no on off True False Null ~", flags: fHashStart | fKeyColon, sp: spYAML,
}

var toml = Lang{
	line: "#", quotes: "\"'", triple: "\"'", noEsc: "'",
	cn: "true false", flags: fHashStart, sp: spTOML,
}

var sql = Lang{
	line: "--", block: "/* */", quotes: "\"'", dbl: "'\"", noEsc: "'\"", multi: "'",
	kw:    "select from where and or not in is as on join inner outer left right full cross natural group by order having limit offset union all distinct insert into values update set delete create alter drop table index view database schema primary key foreign references unique default check constraint add column begin commit rollback transaction case when then else end exists between like ilike with recursive returning if cascade truncate grant revoke asc desc using over partition rows range window explain analyze",
	ty:    "int integer bigint smallint tinyint serial bigserial boolean bool varchar char text date time timestamp timestamptz datetime decimal numeric float double real json jsonb uuid blob bytea",
	cn:    "null true false",
	flags: fCall | fFold,
}

var css = Lang{
	block: "/* */", quotes: "\"'", flags: fDash, sp: spCSS,
}

var markdown = Lang{sp: spMarkdown}

var html = Lang{sp: spHTML}

var dockerfile = Lang{
	line: "#", quotes: "\"'",
	kw:    "from run cmd label maintainer expose env add copy entrypoint volume user workdir arg onbuild stopsignal healthcheck shell as",
	flags: fShell | fHashStart | fFold, sp: spDockerfile,
}

var makefile = Lang{
	line: "#", quotes: "\"'",
	kw:    "include -include sinclude ifeq ifneq ifdef ifndef else endif define endef export unexport override vpath",
	flags: fShell | fHashStart, sp: spMakefile,
}

var diff = Lang{sp: spDiff}
