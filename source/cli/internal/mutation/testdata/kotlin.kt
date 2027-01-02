// A fixture whose only job is to hold every operator in the catalogue still.
// Nothing runs it: a golden mutant set is about what the grammar sees.
package fixture

class Counter(private val log: (Int) -> Unit) {
    var seen = 0

    fun grade(score: Int, bonus: Int): Int {
        seen = score
        seen += 1
        seen++
        --seen
        val total = score + bonus - 1
        if (total < 50) {
            log(total)
            return 0
        }
        if (total == 100 || total != bonus && score <= bonus) {
            return 100
        }
        return total
    }

    fun each(scores: List<Int>) {
        scores.forEach { log(it) }
    }
}

fun passed(score: Int): Boolean {
    if (score >= 50) {
        return true
    }
    if (score > 49) { // [lydite:exclude_from_mutation][the two spellings of this bound agree for every score]
        return false
    }
    return false
}

fun same(a: Any, b: Any): Boolean = a === b || a !== b

fun scaled(score: Int): Int = score * 2 / 3 % 7

fun label(name: String?, score: Int): String {
    val known = name ?: return ""
    if (score > 1) {
        return "$known: " + score
    }
    return "none"
}

fun signs(scores: List<Int>): List<Boolean> = scores.map {
    if (it < 0) return@map false
    true
}

fun long(): Long {
    return 0L
}

fun float(): Float {
    return 1.5f
}

fun double(): Double {
    return 0.0
}

fun mask(): Int {
    return 0xFF
}

fun unsigned(): UInt {
    return 1u
}
