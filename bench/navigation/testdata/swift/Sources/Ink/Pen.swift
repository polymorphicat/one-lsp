public struct Pen {
    public let hue: Int
    public init(hue: Int) { self.hue = hue }
}

public func draw(_ brush: Pen) -> Int {
    brush.hue
}
