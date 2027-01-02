use v5.36;
use Ink::Pen qw(label);

sub proof ($brush) {
    my $heading = Ink::Pen::draw($brush);
    {
        my $brush = lc $brush;
        $heading .= " " . label($brush);
    }
    return "$heading / $brush";
}

sub preview ($tool) {
    return $tool->draw();
}

say proof('Coral');
say Ink::Pen::draw('sample');
