(ns paint.caller
  (:require [paint.ink :as pen :refer [draw]]))

(defn sample [brush]
  (let [title (pen/draw brush)
        brush (draw brush)]
    [title brush]))

(defn sketch [draw]
  (draw "Navy"))

(defn -main [& _]
  (println (sample "Coral")))

#_(pen/draw "ignored")
'(pen/draw "data")
