package Ink::Pen;

use v5.36;
use Exporter 'import';
our @EXPORT_OK = qw(label);

sub draw ($brush) {
    my $clean = uc $brush;
    return "[$clean]";
}

sub label {
    my ($brush) = @_;
    return draw($brush);
}

1;
