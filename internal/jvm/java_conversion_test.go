package jvm

import "testing"

const numericAPI = `package api;
public class Numbers {
    public static void tiny(byte value) {}
    public static void wide(long value) {}
    public static void boxed(Long value) {}
    public static void select(short value) {}
    public static void select(double value) {}
    public static void pair(int code, short value) {}
    public static <T> void generic(T value) {}
    public static int count() { return 127; }
}`

const javaNumericOK = `package app;
import api.Numbers;
class Service {
    static final int LIMIT = 64;
    byte minimum = -128;
    byte maximum = (127);
    Byte high = +127;
    short floor = -32_768;
    Short ceiling = 0x7FFF;
    Character letter = 0b1_1111;
    char upper = 65_535;
    byte allBits = 0xffff_ffff;
    byte smaller = LIMIT + 1;
    byte color = 'A';
    byte fromConstant() { return LIMIT; }
    void test(Byte tiny, Integer integer, Short small, Character ch, long big) {
        long primitive = integer;
        double decimal = 1;
        Long number = big;
        int promoted = ch + tiny;
        Long absent = null;
        Numbers.tiny(tiny);
        Numbers.wide(integer);
        Numbers.wide(ch);
        Numbers.boxed(big);
        Numbers.boxed(null);
        Numbers.select(1);
        Numbers.pair(ch, tiny);
        Numbers.<Long>generic(1L);
    }
}`

const javaNumericBad = `package app;
import api.Numbers;
class Service {
    byte negative = -129;
    Byte high = 128;
    short large = (32_768);
    Short floor = -32769;
    char below = -1;
    Character above = 0x1_0000;
    byte binary = 0b1000_0000;
    Byte octal = 0200;
    Long number = 1;
    Double decimal = 1L;
    Float narrowed = 2.5;
    byte tiny() { return Numbers.count(); }
    char upper() { return 65536; }
    void test(int integer, byte tiny, char ch, short small) {
        Numbers.tiny(1);
        Numbers.tiny(small);
        Numbers.tiny(ch);
        Numbers.boxed(integer);
        Numbers.boxed(2);
        Numbers.pair(3, 4);
        Numbers.pair(5, ch);
        Numbers.wide(-2.5);
        Numbers.<Long>generic(3);
        Numbers.tiny(tiny + tiny);
    }
}`

func TestJavaNumericConversions(t *testing.T) {
	idx := workspace(t, map[string]string{"file:///api/Numbers.java": numericAPI})
	checkJavaProblems(t, idx, javaNumericOK)
	const src = javaNumericBad
	checkJavaProblems(t, idx, src,
		javaProblem{"jvm.assignment", pos(t, src, "negative = |-129")},
		javaProblem{"jvm.assignment", pos(t, src, "high = |128")},
		javaProblem{"jvm.assignment", pos(t, src, "large = |(32_768)")},
		javaProblem{"jvm.assignment", pos(t, src, "floor = |-32769")},
		javaProblem{"jvm.assignment", pos(t, src, "below = |-1")},
		javaProblem{"jvm.assignment", pos(t, src, "above = |0x1_0000")},
		javaProblem{"jvm.assignment", pos(t, src, "binary = |0b1000_0000")},
		javaProblem{"jvm.assignment", pos(t, src, "octal = |0200")},
		javaProblem{"jvm.assignment", pos(t, src, "number = |1")},
		javaProblem{"jvm.assignment", pos(t, src, "decimal = |1L")},
		javaProblem{"jvm.assignment", pos(t, src, "narrowed = |2.5")},
		javaProblem{"jvm.return", pos(t, src, "return |Numbers.count")},
		javaProblem{"jvm.return", pos(t, src, "return |65536")},
		javaProblem{"jvm.argument", pos(t, src, "tiny(|1)")},
		javaProblem{"jvm.argument", pos(t, src, "tiny(|small)")},
		javaProblem{"jvm.argument", pos(t, src, "tiny(|ch)")},
		javaProblem{"jvm.argument", pos(t, src, "boxed(|integer)")},
		javaProblem{"jvm.argument", pos(t, src, "boxed(|2)")},
		javaProblem{"jvm.argument", pos(t, src, "pair(3, |4)")},
		javaProblem{"jvm.argument", pos(t, src, "pair(5, |ch)")},
		javaProblem{"jvm.argument", pos(t, src, "wide(|-2.5)")},
		javaProblem{"jvm.argument", pos(t, src, "generic(|3)")},
		javaProblem{"jvm.argument", pos(t, src, "tiny(|tiny + tiny)")},
	)
}
