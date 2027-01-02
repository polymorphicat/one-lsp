require_relative "lib/ink"

def proof(brush)
  heading = Ink::Pen.draw(brush)
  sample = Ink::Pen.new.draw(brush)
  "#{heading} / #{sample}"
end

puts Ink::Pen.draw("samples")
puts proof(" Coral ")
