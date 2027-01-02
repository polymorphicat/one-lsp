module Ink
  class Pen
    def self.draw(brush)
      "[#{brush.strip.upcase}]"
    end

    def draw(brush)
      brush.strip.downcase
    end
  end
end
