#include "api.hpp"

namespace art {
struct Red : Pen {
    int draw(int n) override { return n; }
};
}
