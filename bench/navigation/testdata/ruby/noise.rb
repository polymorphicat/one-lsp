module Ink
  class Pen
    def self.draw(brush)
      brush.reverse
    end

    def self.wipe(brush)
      brush.clear
    end
  end
end
