package library;

import java.util.List;
import java.util.Map;
import java.io.IOException;

public abstract class Box<T extends Number & Comparable<T>> {
    public Map<String, List<? super T[]>> values;
    public abstract T get();
    public abstract <R extends CharSequence> Map<T, ? extends List<R>> convert(
        List<? super T> items, R[] prefix) throws IOException;
}
