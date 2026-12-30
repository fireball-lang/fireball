; Keywords

"pub" @keyword
"mut" @keyword

"mod" @keyword
"import" @keyword

"struct" @keyword
"enum" @keyword
"union" @keyword
"interface" @keyword
"impl" @keyword
"type" @keyword
"func" @keyword @keyword.function

"const" @keyword

"var" @keyword
"if" @keyword @keyword.control.conditional
"else" @keyword @keyword.control.conditional
"match" @keyword @keyword.control.conditional
"while" @keyword @keyword.control.repeat
"for" @keyword @keyword.control.repeat
"in" @keyword @keyword.control.repeat
"defer" @keyword @keyword.control

"return" @keyword @keyword.control.return
"break" @keyword @keyword.control
"continue" @keyword @keyword.control

"with" @keyword
"as" @keyword
"or" @keyword

"sizeof" @keyword
"alignof" @keyword
"offsetof" @keyword
"typeof" @keyword

; Mod

(mod path: (identifier) @type @namespace)

; Import

(import path: (identifier) @type @namespace)
(import name: (identifier) @type @namespace)

(import symbol: (identifier) @variable)
((import symbol: (identifier) @type) (#match? @type "^[A-Z]"))

; Declarations

(type_alias name: (identifier) @type)
(type_alias type_param: (type_param name: (identifier) @type @type.parameter))

(struct name: (identifier) @type)
(struct type_param: (type_param name: (identifier) @type @type.parameter))
(struct field: (field name: (identifier) @property))

(enum name: (identifier) @enum)
(enum_case name: (identifier) @variant)

(union name: (identifier) @enum)
(union type_param: (type_param name: (identifier) @type @type.parameter))
(union_case name: (identifier) @variant)
(union_case_field name: (identifier) @property)

(interface name: (identifier) @type)
(interface type_param: (type_param name: (identifier) @type @type.parameter))

(impl type_param: (type_param name: (identifier) @type @type.parameter))

(associated_type name: (identifier) @type)
(associated_const name: (identifier) @constant)

(const name: (identifier) @constant)

(global_var name: (identifier) @variable @variable.global)

(func name: (identifier) @function)
(func type_param: (type_param name: (identifier) @type @type.parameter))
(func receiver: (identifier) @keyword)
(func param: (param name: (identifier) @variable.parameter))

(type_param name: (identifier) @type @type.parameter)

; Statements

((arm pattern: (identifier_expr) @keyword) (#eq? @keyword "_"))

(for_each binding_name: (identifier) @variable)

; Expressions

(identifier_expr (identifier) @variable)

(member_expr name: (identifier) @property)

(call_expr callee: (identifier_expr (identifier) @function))
(call_expr callee: (member_expr name: (identifier) @function @function.method))

(identifier_expr (identifier) @namespace . "::")

((identifier_expr (identifier) @keyword) (#eq? @keyword "self"))

(var name: (identifier) @variable)

(offsetof field: (identifier) @property)

(struct_initializer (identifier) @type)
(struct_initializer (identifier) @namespace . "::")
(struct_initializer field: (field_initializer name: (identifier) @property))

(hover_case_field name: (identifier) @property)

(with_expr field: (field_initializer name: (identifier) @property))

; Operators

[
    "=" "+=" "-=" "*=" "/=" "%=" "<<=" ">>=" ">>>=" "|=" "^=" "&="
    "+" "-" "/" "%"
    "++" "--" "?" "..." "=>"
    "<<" ">>" ">>>"
    "&" "|" "^"
    "!" "&&" "||"
    "==" "!="
    "~"
    "<" "<=" ">" ">="
] @operator

(prefix_expr "*" @operator)

(binary_expr "*" @operator)

"..." @punctuation.special

"::" @punctuation.delimiter

; Types

(primitive_type) @type.builtin

(array_type size: (number) @number)

(reference_type "&" @punctuation.special)
(pointer_type "*" @punctuation.special)
(variadic_type "..." @punctuation.special)

(identifier_type (identifier) @type)
(identifier_type (identifier) @namespace . "::")

((identifier_type) @type.builtin (#eq? @type.builtin "never"))

; Attributes

(attribute_group "#" @punctuation.special)

(required_attribute) @attribute
(init_attribute) @attribute
(test_attribute "test" @attribute)
(extern_attribute) @attribute
(link_name_attribute "link_name" @attribute)
(repr_attribute "repr" @attribute)
(repr_attribute layout: [ "Fireball" "C" "Packed" "Union" ] @attribute)
(intrinsic_attribute "intrinsic" @attribute)
(intrinsic_attribute kind: [ "syscall" "memcpy" "memmove" "memset" "volatile_read" "volatile_write" ] @attribute)
(cfg_attribute "cfg" @attribute)
(deprecated_attribute "deprecated" @attribute)
(derive_attribute "derive" @attribute)
(derive_attribute interface: (identifier) @type)

(option_cfg name: (identifier) @attribute)
(call_cfg name: (identifier) @attribute)

; Literals

(bool) @boolean
((number) @number @number.float (#match? @number.float "[0-9]+\\.[0-9]+"))
(number) @number
(char) @string
(string) @string
(null_expr) @constant.builtin

; Other

(comment) @comment
((comment) @comment.doc (#match? @comment.doc "(^/// |^///$)"))

[ "(" ")" "[" "]" "{" "}" ] @punctuation.bracket
[ "," ";" ":" "."         ] @punctuation.delimiter
