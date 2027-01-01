import 'pen.dart';

int blend(Pen brush) {
  final x = brush.draw(1);
  return x + brush.draw(2);
}
