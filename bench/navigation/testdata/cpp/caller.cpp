#include "api.hpp"

int use(art::Pen &brush) {
    int x = brush.draw(1);
    return x + brush.draw(2);
}
