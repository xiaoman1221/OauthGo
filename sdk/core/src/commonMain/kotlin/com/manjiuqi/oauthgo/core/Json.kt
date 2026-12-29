package com.manjiuqi.oauthgo.core

/**
 * 极简 JSON 解析器（共享核心零第三方依赖策略：鸿蒙等新目标生态成熟前不引入序列化库）。
 *
 * 输出类型映射：
 *   object -> Map<String, Any?>，array -> List<Any?>，
 *   string -> String，integer -> Long，double -> Double，bool -> Boolean，null -> null
 */
object Json {

    class SyntaxError(message: String, val position: Int) : Exception("$message (位置 $position)")

    fun parse(text: String): Any? {
        val p = Parser(text)
        p.skipWhitespace()
        val value = p.parseValue()
        p.skipWhitespace()
        if (!p.atEnd()) throw p.error("存在多余的字符")
        return value
    }

    /** 解析并断言顶层为对象；失败抛 [SyntaxError]。 */
    fun parseObject(text: String): Map<String, Any?> {
        val v = parse(text)
        if (v !is Map<*, *>) throw SyntaxError("顶层不是 JSON 对象", 0)
        @Suppress("UNCHECKED_CAST")
        return v as Map<String, Any?>
    }

    private class Parser(private val text: String) {
        private var pos = 0

        fun atEnd(): Boolean = pos >= text.length

        fun error(message: String): SyntaxError = SyntaxError(message, pos)

        fun skipWhitespace() {
            while (pos < text.length && text[pos] in " \t\r\n") pos++
        }

        fun parseValue(): Any? {
            if (atEnd()) throw error("意外的结尾")
            return when (val c = text[pos]) {
                '{' -> parseObject()
                '[' -> parseArray()
                '"' -> parseString()
                't' -> { expect("true"); true }
                'f' -> { expect("false"); false }
                'n' -> { expect("null"); null }
                else ->
                    if (c == '-' || c in '0'..'9') {
                        parseNumber()
                    } else {
                        throw error("非法字符 '$c'")
                    }
            }
        }

        fun expect(word: String) {
            if (pos + word.length > text.length || text.substring(pos, pos + word.length) != word) {
                throw error("期望 '$word'")
            }
            pos += word.length
        }

        fun parseObject(): Map<String, Any?> {
            pos++
            val result = LinkedHashMap<String, Any?>()
            skipWhitespace()
            if (!atEnd() && text[pos] == '}') {
                pos++
                return result
            }
            while (true) {
                skipWhitespace()
                if (atEnd() || text[pos] != '"') throw error("对象键必须为字符串")
                val key = parseString()
                skipWhitespace()
                if (atEnd() || text[pos] != ':') throw error("缺少 ':'")
                pos++
                skipWhitespace()
                result[key] = parseValue()
                skipWhitespace()
                if (atEnd()) throw error("对象未闭合")
                when (text[pos]) {
                    ',' -> pos++
                    '}' -> { pos++; return result }
                    else -> throw error("缺少 ',' 或 '}'")
                }
            }
        }

        fun parseArray(): List<Any?> {
            pos++
            val result = ArrayList<Any?>()
            skipWhitespace()
            if (!atEnd() && text[pos] == ']') {
                pos++
                return result
            }
            while (true) {
                skipWhitespace()
                result.add(parseValue())
                skipWhitespace()
                if (atEnd()) throw error("数组未闭合")
                when (text[pos]) {
                    ',' -> pos++
                    ']' -> { pos++; return result }
                    else -> throw error("缺少 ',' 或 ']'")
                }
            }
        }

        fun parseString(): String {
            pos++
            val sb = StringBuilder()
            while (true) {
                if (atEnd()) throw error("字符串未闭合")
                when (val c = text[pos]) {
                    '"' -> { pos++; return sb.toString() }
                    '\\' -> {
                        pos++
                        if (atEnd()) throw error("转义序列不完整")
                        when (val e = text[pos]) {
                            '"' -> sb.append('"')
                            '\\' -> sb.append('\\')
                            '/' -> sb.append('/')
                            'b' -> sb.append('\b')
                            'f' -> sb.append('\u000C')
                            'n' -> sb.append('\n')
                            'r' -> sb.append('\r')
                            't' -> sb.append('\t')
                            'u' -> {
                                if (pos + 4 >= text.length) throw error("\\u 转义不完整")
                                val hex = text.substring(pos + 1, pos + 5)
                                val code = hex.toIntOrNull(16) ?: throw error("非法 \\u 转义 '$hex'")
                                sb.append(code.toChar())
                                pos += 4
                            }
                            else -> throw error("非法转义 '\\$e'")
                        }
                        pos++
                    }
                    else -> { sb.append(c); pos++ }
                }
            }
        }

        fun parseNumber(): Any {
            val start = pos
            if (text[pos] == '-') pos++
            while (pos < text.length && text[pos] in '0'..'9') pos++
            var isDouble = false
            if (pos < text.length && text[pos] == '.') {
                isDouble = true
                pos++
                while (pos < text.length && text[pos] in '0'..'9') pos++
            }
            if (pos < text.length && (text[pos] == 'e' || text[pos] == 'E')) {
                isDouble = true
                pos++
                if (pos < text.length && (text[pos] == '+' || text[pos] == '-')) pos++
                while (pos < text.length && text[pos] in '0'..'9') pos++
            }
            val raw = text.substring(start, pos)
            return if (isDouble) raw.toDouble() else raw.toLongOrNull() ?: raw.toDouble()
        }
    }
}
