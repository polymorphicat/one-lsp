#include "api.hpp"

struct Blue : art::Pen {
    int draw(int n) override { return n + 1; }
};
