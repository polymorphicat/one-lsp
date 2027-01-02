(ns paint.ink)

(defn draw [brush]
  (str "[" brush "]"))

(defn- wipe [brush] brush)
